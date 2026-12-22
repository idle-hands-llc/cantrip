package daemon

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

// PreviewSession is ordinary preview ownership evidence. A refresh never acquires it.
type PreviewSession struct {
	DaemonID string `json:"daemon_id"`
	Session  uint64 `json:"session"`
	Acquired bool   `json:"acquired"`
}

func PreviewStopCommand(daemonID, session string) (string, bool) {
	if len(daemonID) != 26 || strings.Trim(daemonID, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return "", false
	}
	seq, err := strconv.ParseUint(session, 10, 64)
	if err != nil || seq == 0 {
		return "", false
	}
	return fmt.Sprintf("preview_stop_if %s %d", daemonID, seq), true
}

func (d *Daemon) stopPreviewCommand(args string) Response {
	id, text, _ := strings.Cut(args, " ")
	if _, ok := PreviewStopCommand(id, text); !ok {
		return Response{Error: "invalid preview session"}
	}
	seq, _ := strconv.ParseUint(text, 10, 64)
	return d.stopMatchingPreview(nil, &PreviewSession{DaemonID: id, Session: seq})
}

type previewLease struct {
	ctx          context.Context
	cancel       context.CancelFunc
	seq          uint64 // Assigned under d.mu when the connection acquires preview.
	sim          bool
	events       chan ThemeDevEvent
	captureError string // Protected by d.mu, set before ending a failed live preview.
}

func (p *previewLease) sendThemeResult(event ThemeDevEvent) {
	select {
	case <-p.events: // An unread diagnostic has been superseded.
	default:
	}
	p.events <- event
}

func (d *Daemon) previewMetadataLocked() (owner, mode string) {
	if d.phase != "preview" {
		return "", ""
	}
	if d.previewOwner == nil {
		return "picker", "live"
	}
	if d.previewOwner.sim {
		return "dev", "synthetic"
	}
	return "dev", "live"
}

func (d *Daemon) StartPreview() Response { return d.startPreview(nil, "", "") }

func (d *Daemon) startPreview(owner *previewLease, style, mode string) Response {
	d.mu.Lock()
	if (d.phase != "idle" && d.phase != "preview") || d.previewOwner != nil || (owner != nil && d.phase != "idle") {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: false, Phase: phase, Note: "already active"}
	}
	if owner != nil && owner.ctx.Err() != nil {
		d.mu.Unlock()
		return Response{OK: false, Phase: "idle", Canceled: true}
	}
	d.loadSessionConfigLocked()
	if owner == nil && d.cfg.GlowStyle == config.NoGlow {
		cleanup := d.endPickerPreviewLocked()
		gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
		d.mu.Unlock()
		d.writeStateOrdered(gen, snap)
		cleanup()
		return Response{OK: true, Phase: snap.Phase, Note: "the glow is off", State: &snap}
	}
	if mode == "" {
		mode = d.cfg.GlowTarget
	}
	d.targetGen++
	targetGen := d.targetGen
	if d.phase == "preview" {
		d.selectThemeLocked(d.cfg.GlowStyle)
		seq := d.sessionSeq
		d.mu.Unlock()
		return d.refreshPreviewTarget(mode, seq, targetGen)
	}

	d.phase = "preview"
	d.pcm = nil
	d.canceled = false
	d.sessionSeq++
	seq := d.sessionSeq
	d.target = platform.Target{}
	d.previewOwner = owner
	parentCtx := context.Background()
	var proof *PreviewSession
	if owner == nil {
		if d.previewDaemonID == "" {
			d.previewDaemonID = rand.Text()
		}
		proof = &PreviewSession{DaemonID: d.previewDaemonID, Session: seq, Acquired: true}
		style = d.cfg.GlowStyle
	} else {
		owner.seq = seq
		parentCtx = owner.ctx
	}
	previewCtx, cancel := context.WithCancel(parentCtx)
	d.previewCancel = cancel
	d.selectThemeLocked(style)
	rate := d.cfg.SampleRate
	if rate <= 0 {
		rate = 16000
	}
	noiseFloor := d.cfg.NoiseFloor
	sim := owner != nil && owner.sim
	var opening chan struct{}
	if !sim {
		opening = make(chan struct{})
		d.previewOpening = opening
	}
	previousCleanup := d.captureCleanup
	d.mu.Unlock()
	if opening != nil {
		defer close(opening)
	}

	targetCh := make(chan platform.Target, 1)
	go func() { targetCh <- d.currentTarget(mode) }()

	var stream audio.CaptureStream
	if !sim {
		if previousCleanup != nil {
			<-previousCleanup
		}
		d.mu.Lock()
		active := d.phase == "preview" && d.sessionSeq == seq
		d.mu.Unlock()
		if !active {
			return Response{OK: false, Canceled: true}
		}
		var err error
		stream, err = d.startCaptureFn(rate)
		if err != nil {
			errMsg := fmt.Sprintf("audio capture error: %v", err)
			d.mu.Lock()
			if d.phase != "preview" || d.sessionSeq != seq {
				d.mu.Unlock()
				return Response{OK: false, Canceled: true}
			}
			d.lastError = errMsg
			// There's no stream to clean up or opening to wait for here.
			d.previewOpening = nil
			cleanup := d.endPreviewLocked()
			d.phase = "idle"
			d.advanceThemeSessionLocked(owner != nil)
			gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
			d.mu.Unlock()
			cleanup()
			d.writeStateOrdered(gen, snap)
			d.emitNotify("cantrip", errMsg)
			return Response{OK: false, Phase: "idle", Error: errMsg}
		}
	}

	var target platform.Target
	select {
	case target = <-targetCh:
	case <-previewCtx.Done():
		// Don't let a focus lookup delay capture cleanup or recording.
	}

	d.mu.Lock()
	if d.phase != "preview" || d.sessionSeq != seq || previewCtx.Err() != nil {
		d.mu.Unlock()
		if stream != nil {
			stream.Stop()
			_ = stream.Close()
		}
		return Response{OK: false, Canceled: true}
	}
	var doneCh chan struct{}
	if stream != nil {
		doneCh = make(chan struct{})
		d.capture, d.captureDone = stream, doneCh
	}
	d.previewOpening = nil
	if d.targetGen == targetGen {
		d.target = target
	}
	target = d.target
	d.sendFrameLocked("listening", 0.12, nil, nil)
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	selected := d.style
	d.mu.Unlock()

	d.writeStateOrdered(gen, snap)
	if sim {
		go d.syntheticPreview(owner)
	} else {
		go d.captureLoop(stream, doneCh, seq, rate, noiseFloor, false)
	}
	return Response{OK: true, Phase: "preview", Target: &target, Style: selected, State: &snap, PreviewSession: proof}
}

func (d *Daemon) refreshPreviewTarget(mode string, seq, targetGen uint64) Response {
	target := d.currentTarget(mode)
	d.mu.Lock()
	if d.phase != "preview" || d.sessionSeq != seq || d.previewOwner != nil || d.targetGen != targetGen {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: true, Phase: phase}
	}
	d.target = target
	if d.overlayActive {
		d.sendFrameLocked("listening", d.overlayLevel, d.overlayBands, d.overlayWave)
	}
	style := d.style
	proof := &PreviewSession{DaemonID: d.previewDaemonID, Session: seq}
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	d.mu.Unlock()
	d.writeStateOrdered(gen, snap)
	return Response{OK: true, Phase: "preview", Target: &target, Style: style, State: &snap, PreviewSession: proof}
}

func (d *Daemon) StopPreview() Response { return d.stopPreview(nil) }

func (d *Daemon) stopPreview(owner *previewLease) Response {
	return d.stopMatchingPreview(owner, nil)
}

func (d *Daemon) stopMatchingPreview(owner *previewLease, expected *PreviewSession) Response {
	d.mu.Lock()
	if d.phase != "preview" || d.previewOwner != owner || (owner != nil && owner.seq != d.sessionSeq) ||
		(expected != nil && (expected.DaemonID != d.previewDaemonID || expected.Session != d.sessionSeq)) {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: true, Phase: phase}
	}
	cleanup := d.endPreviewLocked()
	d.phase = "idle"
	d.advanceThemeSessionLocked(owner != nil)
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	d.mu.Unlock()
	d.writeStateOrdered(gen, snap)
	cleanup()
	return Response{OK: true, Phase: "idle"}
}

// endPickerPreviewLocked ends an ordinary preview when the glow is off, so the microphone is not
// left on with nothing to show. Run the returned cleanup outside the lock.
func (d *Daemon) endPickerPreviewLocked() func() {
	if d.phase != "preview" || d.previewOwner != nil {
		return func() {}
	}
	cleanup := d.endPreviewLocked()
	d.phase = "idle"
	d.advanceThemeSessionLocked(false)
	return cleanup
}

// endPreviewLocked releases the preview and detaches capture. The caller must
// advance the session and cancel or replace theme work under the same lock,
// then run cleanup outside it.
func (d *Daemon) endPreviewLocked() func() {
	d.sendFrameLocked("idle", 0, nil, nil)
	if d.previewCancel != nil {
		d.previewCancel()
		d.previewCancel = nil
	}
	if d.previewOwner != nil {
		// A known-broken source can keep its last good shader only in dev preview.
		if d.themeError != "" {
			d.clearThemeArtifactLocked()
		}
		d.previewOwner.cancel()
		d.previewOwner = nil
	}
	stream, done, opening := d.capture, d.captureDone, d.previewOpening
	d.capture, d.captureDone, d.previewOpening = nil, nil, nil
	prior := d.captureCleanup
	cleaned := make(chan struct{})
	d.captureCleanup = cleaned
	return func() {
		defer close(cleaned)
		if opening != nil {
			<-opening // A preempted opening closes its own stale stream.
		} else if prior != nil {
			<-prior
		}
		stopCapture(stream, done)
	}
}

func (d *Daemon) syntheticPreview(owner *previewLease) {
	ticker := time.NewTicker(32 * time.Millisecond)
	defer ticker.Stop()
	for i := 0; ; i = (i + 1) % 128 {
		t := 2 * math.Pi * float64(i) / 128
		pulse := 0.5 + 0.5*math.Sin(4*t)
		level := 0.06 + 0.76*pulse*pulse
		bands := []float64{level, level * (0.6 + 0.3*math.Sin(t)), level * 0.44, level * 0.22}
		wave := make([]float64, audio.WaveSamples)
		for j := range wave {
			x := 2 * math.Pi * float64(j) / float64(len(wave))
			wave[j] = level * (0.8*math.Sin(3*x+t) + 0.2*math.Sin(7*x-5*t))
		}
		d.mu.Lock()
		if d.phase != "preview" || d.previewOwner != owner || d.sessionSeq != owner.seq || owner.ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		d.sendFrameLocked("listening", level, bands, wave)
		d.mu.Unlock()
		select {
		case <-owner.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
