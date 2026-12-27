package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/overlay"
	"github.com/idle-hands-llc/cantrip/internal/paste"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/postprocess"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

type StateSnapshot struct {
	PID                int    `json:"pid"`
	Phase              string `json:"phase"`
	Hotkey             string `json:"hotkey"`
	Endpoint           string `json:"endpoint"`
	Model              string `json:"model"`
	ASRMode            string `json:"asr_mode"`
	ASRPrefer          string `json:"asr_prefer"`
	LocalEndpoint      string `json:"local_endpoint"`
	LocalModel         string `json:"local_model"`
	RemoteEndpoint     string `json:"remote_endpoint"`
	RemoteModel        string `json:"remote_model"`
	LastASRKind        string `json:"last_asr_kind"`
	LastASRFallback    bool   `json:"last_asr_fallback"`
	GlowTarget         string `json:"glow_target"`
	GlowStyle          string `json:"glow_style"`                // Configured (including the environment override).
	RequestedStyle     string `json:"requested_style,omitempty"` // Requested of the overlay, not GPU confirmation.
	ThemeStyle         string `json:"theme_style,omitempty"`
	ThemeStatus        string `json:"theme_status,omitempty"`
	ThemeError         string `json:"theme_error,omitempty"`
	Session            uint64 `json:"session,omitempty"`
	PreviewOwner       string `json:"preview_owner,omitempty"`
	PreviewMode        string `json:"preview_mode,omitempty"`
	PasteMode          string `json:"paste_mode"`
	Sounds             bool   `json:"sounds"`
	PostProcessEnabled bool   `json:"postprocess_enabled"`
	PostProcessModel   string `json:"postprocess_model"`
	// Cleanup is failing, so dictations skip it until a background check succeeds.
	PostProcessDegraded bool   `json:"postprocess_degraded"`
	LastText            string `json:"last_text"`
	LastError           string `json:"last_error"`
	LastLatencyMs       int64  `json:"last_latency_ms"`
	LastASRLatencyMs    int64  `json:"last_asr_latency_ms"`
	LastLLMLatencyMs    int64  `json:"last_llm_latency_ms"`
	Deliveries          uint64 `json:"deliveries"` // Texts pasted or copied since the daemon started.
	UpdatedAt           int64  `json:"updated_at"`
}

type Response struct {
	OK             bool             `json:"ok"`
	Phase          string           `json:"phase,omitempty"`
	Note           string           `json:"note,omitempty"`
	Skipped        string           `json:"skipped,omitempty"`
	Canceled       bool             `json:"canceled,omitempty"`
	DurationSec    float64          `json:"duration_sec,omitempty"`
	Target         *platform.Target `json:"target,omitempty"`
	Style          string           `json:"style,omitempty"`
	State          *StateSnapshot   `json:"state,omitempty"`
	Error          string           `json:"error,omitempty"`
	ThemeRoots     *ThemeRoots      `json:"theme_roots,omitempty"`
	PreviewSession *PreviewSession  `json:"preview_session,omitempty"`
}

type cleanupSettings struct {
	config     config.PostProcessConfig
	vocabulary []string
}

type recordingAudio struct {
	rate                   int
	noiseFloor, minSeconds float64
}

func captureAudioSettings(cfg config.Config) recordingAudio {
	rate := cfg.SampleRate
	if rate <= 0 {
		rate = 16000
	}
	return recordingAudio{rate, cfg.NoiseFloor, cfg.MinSeconds}
}

type Daemon struct {
	configPath         string
	statePath          string
	sockPath           string
	recordingsDir      string
	runtimeDir         string
	overlay            overlay.Sender
	overlayQueue       *overlay.Queue
	closeOverlay       func()
	themeStore         themes.Store
	themeCacheIdentity string

	// Injectable hooks for tests
	startCaptureFn    func(int) (audio.CaptureStream, error)
	currentTargetFn   func(string) platform.Target
	armEscapeFn       func(string, string) dictationEscapeLease
	transcribeRouteFn func(context.Context, []byte, config.Config) (asr.Result, error)
	postprocessFn     func(context.Context, string, config.PostProcessConfig, []string) (string, error)
	checkCleanupFn    func(context.Context, config.PostProcessConfig) error
	destinationFn     func(context.Context) (platform.Destination, error)
	pasteFn           func(string, string, platform.Destination) (<-chan error, error)
	copyFn            func(context.Context, string) error
	cueFn             func(string, bool)
	notifyFn          func(string, string)
	onTranscribeDone  func()
	overlayProbeFn    func(context.Context) error
	prepareThemeFn    func(context.Context, string, [32]byte) (*themes.Artifact, error)
	loadConfigFn      func(string) (config.Config, error)
	syncBindingFn     func(hotkey string) error
	configStamp       fileStamp // The config file as New read it.
	// How often dictation re-reads the focused window; zero means targetPollInterval.
	targetInterval time.Duration

	reloadMu        sync.Mutex // Serialize config reloads without blocking capture.
	themeDevReplies sync.WaitGroup

	// stateMu + stateGen ensure an older state snapshot can never overwrite a newer session's state.
	stateMu         sync.Mutex
	writtenStateGen uint64

	mu               sync.Mutex
	stateGen         uint64
	sessionConfigGen uint64
	cfg              config.Config
	configErr        string
	hotkeyErr        string
	phase            string
	sessionSeq       uint64
	capture          audio.CaptureStream
	captureDone      chan struct{}
	dictationEscape  dictationEscapeLease
	escapeDone       chan struct{}
	transcribeCancel context.CancelFunc
	pcm              []byte
	target           platform.Target
	style            string
	canceled         bool
	deliveries       uint64
	lastText         string
	lastError        string
	lastASRKind      string
	lastASRFallback  bool
	lastLatencyMs    int64
	lastASRLatencyMs int64
	lastLLMLatencyMs int64

	recordingAudio   recordingAudio
	recordingCleanup cleanupSettings
	cleanupOutage    *config.PostProcessConfig // The settings that are failing, or nil.
	previewOwner     *previewLease
	previewDaemonID  string // Initialized under mu on first ordinary preview.
	previewCancel    context.CancelFunc
	previewOpening   chan struct{}
	captureCleanup   chan struct{}
	targetGen        uint64
	themeRequest     *themeRequest
	themeArtifact    *themes.Artifact
	themeID          string
	themeError       string
	overlayActive    bool
	glowShown        bool   // The overlay was last sent a visible frame.
	overlayGen       uint64 // Advances each time the glow appears. Overlays ignore a generation after its idle frame.
	overlayLevel     float64
	overlayBands     []float64
	overlayWave      []float64
}

func New(configPath, hyprLuaPath, cliBinPath, statePath, sockPath string, ov overlay.Sender) *Daemon {
	var cfgErr string
	if err := config.EnsureFile(configPath); err != nil {
		cfgErr = fmt.Sprintf("cannot initialize config (%s): %v", configPath, err)
		fmt.Fprintf(os.Stderr, "[cantrip] error: %s\n", cfgErr)
	}
	loaded := statFile(configPath) // Before Load, so a save during startup still counts as an edit.
	cfg, err := config.Load(configPath)
	if err != nil {
		if cfgErr == "" {
			cfgErr = fmt.Sprintf("invalid config (%s): %v", configPath, err)
			fmt.Fprintf(os.Stderr, "[cantrip] error: %s\n", cfgErr)
		}
		cfg = config.Default()
	}
	stateDir := config.StateDir()
	store := config.ThemeStore()
	d := &Daemon{
		themeStore:         store,
		themeCacheIdentity: store.CacheIdentity(),
		configPath:         configPath,
		statePath:          statePath,
		sockPath:           sockPath,
		recordingsDir:      config.DefaultRecordingsDir(),
		runtimeDir:         config.RuntimeDir(),
		overlay:            ov,
		startCaptureFn:     audio.StartCapture,
		armEscapeFn:        armDictationEscape,
		transcribeRouteFn:  asr.TranscribeWithRoute,
		postprocessFn:      postprocess.Run,
		checkCleanupFn:     postprocess.Check,
		destinationFn:      platform.CurrentDestination,
		pasteFn:            paste.Insert,
		copyFn:             paste.Copy,
		notifyFn:           platform.Notify,
		cfg:                cfg,
		configErr:          cfgErr,
		lastError:          cfgErr,
		phase:              "idle",
		style:              cfg.GlowStyle,
		configStamp:        loaded,
	}
	d.syncBindingFn = func(hotkey string) error {
		_, err := platform.SyncBindingInStateDir(stateDir, hyprLuaPath, hotkey, cliBinPath, true)
		return err
	}
	if probe, ok := ov.(interface{ Check(context.Context) error }); ok {
		d.overlayProbeFn = probe.Check
	}
	if closer, ok := ov.(interface{ Close() }); ok {
		d.closeOverlay = closer.Close
	}
	d.cueFn = func(kind string, enabled bool) {
		audio.PlayCue(d.runtimeDir, kind, enabled)
	}
	// Note: ServeForever acquires the exclusive daemon lock before publishing state.json
	// so a rejected second daemon cannot overwrite a live instance's state file.
	return d
}

func (d *Daemon) snapshotUnlocked() StateSnapshot {
	localEp, localModel := d.cfg.ResolvedLocalASR()
	remoteEp, remoteModel, _ := d.cfg.ResolvedRemoteASR()
	activeEp, activeModel := remoteEp, remoteModel
	if d.cfg.EffectiveASRMode() == "local" || (d.cfg.EffectiveASRMode() == "auto" && d.cfg.EffectiveASRPrefer() == "local") {
		activeEp, activeModel = localEp, localModel
	}
	previewOwner, previewMode := d.previewMetadataLocked()
	var requested, themeID, themeStatus string
	if d.overlayActive {
		requested = d.style
	}
	if d.themeID != "" {
		themeID, themeStatus = d.themeID, "unchecked"
		if d.themeError != "" {
			themeStatus = "error"
		} else if d.themeArtifact != nil {
			themeStatus = "prepared"
		}
	}
	return StateSnapshot{
		RequestedStyle:      requested,
		ThemeStyle:          themeID,
		ThemeStatus:         themeStatus,
		ThemeError:          d.themeError,
		Session:             d.sessionSeq,
		PreviewOwner:        previewOwner,
		PreviewMode:         previewMode,
		PID:                 os.Getpid(),
		Phase:               d.phase,
		Hotkey:              d.cfg.Hotkey,
		Endpoint:            activeEp,
		Model:               activeModel,
		ASRMode:             d.cfg.EffectiveASRMode(),
		ASRPrefer:           d.cfg.EffectiveASRPrefer(),
		LocalEndpoint:       localEp,
		LocalModel:          localModel,
		RemoteEndpoint:      remoteEp,
		RemoteModel:         remoteModel,
		LastASRKind:         d.lastASRKind,
		LastASRFallback:     d.lastASRFallback,
		GlowTarget:          d.cfg.GlowTarget,
		GlowStyle:           d.cfg.GlowStyle,
		PasteMode:           d.cfg.PasteMode,
		Sounds:              d.cfg.Sounds,
		PostProcessEnabled:  d.cfg.PostProcess.Enabled,
		PostProcessModel:    d.cfg.PostProcess.ResolvedModel(),
		PostProcessDegraded: d.cleanupDegradedLocked(d.cfg.PostProcess),
		Deliveries:          d.deliveries,
		LastText:            d.lastText,
		LastError:           strings.TrimSpace(d.lastError + " " + d.hotkeyErr),
		LastLatencyMs:       d.lastLatencyMs,
		LastASRLatencyMs:    d.lastASRLatencyMs,
		LastLLMLatencyMs:    d.lastLLMLatencyMs,
		UpdatedAt:           time.Now().Unix(),
	}
}

func (d *Daemon) nextStateGenLocked() uint64 {
	d.stateGen++
	return d.stateGen
}

func (d *Daemon) writeStateOrdered(gen uint64, snap StateSnapshot) {
	d.stateMu.Lock()
	defer d.stateMu.Unlock()
	if gen < d.writtenStateGen {
		return
	}
	d.writtenStateGen = gen
	WriteStateFile(d.statePath, snap)
}

func (d *Daemon) publishState() {
	d.mu.Lock()
	gen := d.nextStateGenLocked()
	snap := d.snapshotUnlocked()
	d.mu.Unlock()
	d.writeStateOrdered(gen, snap)
}

func WriteStateFile(path string, snap StateSnapshot) {
	if path == "" {
		return
	}
	dir := filepath.Dir(path)
	_ = os.MkdirAll(dir, 0o700)
	data, err := json.Marshal(snap)
	if err != nil {
		return
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".cantrip-state.*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	_ = tmp.Chmod(0o600)
	_ = tmp.Close()
	_ = os.Rename(tmpName, path)
}

func (d *Daemon) emitNotify(title, body string) {
	if d.notifyFn != nil {
		d.notifyFn(title, body)
	}
}

func (d *Daemon) currentTarget(glowTarget string) platform.Target {
	if d.currentTargetFn != nil {
		return d.currentTargetFn(glowTarget)
	}
	return platform.CurrentTarget(glowTarget)
}

func (d *Daemon) Start() Response {
	d.mu.Lock()
	if d.phase != "idle" && d.phase != "preview" {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: false, Phase: phase, Note: "already active"}
	}
	d.loadSessionConfigLocked()
	if d.configErr != "" {
		return d.rejectInvalidConfigLocked()
	}
	var previewCleanup func()
	if d.phase == "preview" {
		previewCleanup = d.endPreviewLocked()
	}
	// Invalidate the preview and reserve dictation in one transition, before
	// stopping the old stream outside the lock.
	d.phase = "listening"
	d.lastError = ""
	d.pcm = nil
	d.canceled = false
	d.sessionSeq++
	seq := d.sessionSeq
	cfg := d.cfg
	d.recordingCleanup = cleanupSettings{cfg.PostProcess, cfg.Vocabulary}
	d.selectThemeLocked(cfg.GlowStyle)
	priorCleanup := d.captureCleanup
	captureAudio := captureAudioSettings(cfg)
	d.recordingAudio = captureAudio
	var reserveGen uint64
	var reserved StateSnapshot
	if previewCleanup != nil {
		reserveGen, reserved = d.nextStateGenLocked(), d.snapshotUnlocked()
	}
	d.mu.Unlock()
	if reserveGen != 0 {
		d.writeStateOrdered(reserveGen, reserved)
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		asr.WarmupConfig(ctx, cfg)
	}()

	targetCh := make(chan platform.Target, 1)
	go func() {
		targetCh <- d.currentTarget(cfg.GlowTarget)
	}()

	if previewCleanup != nil {
		previewCleanup()
	} else if priorCleanup != nil {
		<-priorCleanup
	}
	d.mu.Lock()
	active := d.phase == "listening" && d.sessionSeq == seq
	d.mu.Unlock()
	if !active {
		return Response{OK: false, Phase: "idle", Canceled: true}
	}
	stream, err := d.startCaptureFn(captureAudio.rate)
	if err != nil {
		errMsg := fmt.Sprintf("audio capture error: %v", err)
		d.mu.Lock()
		if d.phase != "listening" || d.sessionSeq != seq {
			d.mu.Unlock()
			return Response{OK: false, Phase: "idle", Canceled: true}
		}
		d.phase = "idle"
		d.lastError = errMsg
		gen := d.nextStateGenLocked()
		snap := d.snapshotUnlocked()
		sounds := d.cfg.Sounds
		d.mu.Unlock()
		d.writeStateOrdered(gen, snap)
		if d.cueFn != nil {
			d.cueFn("error", sounds)
		}
		d.emitNotify("cantrip", errMsg)
		return Response{OK: false, Phase: "idle", Error: errMsg}
	}
	target := <-targetCh

	d.mu.Lock()
	if d.phase != "listening" || d.sessionSeq != seq {
		// Canceled/stopped while starting
		d.mu.Unlock()
		stream.Stop()
		_ = stream.Close()
		return Response{OK: false, Phase: "idle", Canceled: true}
	}
	doneCh := make(chan struct{})
	d.capture = stream
	d.captureDone = doneCh
	if d.armEscapeFn != nil {
		d.dictationEscape = d.armEscapeFn(d.runtimeDir, cfg.Hotkey)
		if d.dictationEscape != nil {
			d.escapeDone = make(chan struct{})
		}
	}
	escapeDone := d.escapeDone
	d.target = target
	style := d.style
	sounds := cfg.Sounds
	d.sendFrameLocked("listening", 0.08, nil, nil)
	gen := d.nextStateGenLocked()
	snap := d.snapshotUnlocked()
	d.mu.Unlock()

	// Publish listening state and play cue BEFORE launching captureLoop so an immediate EOF
	// error snapshot is never overwritten by the opening "listening" state.
	d.writeStateOrdered(gen, snap)
	if d.cueFn != nil {
		d.cueFn("start", sounds)
	}
	go d.captureLoop(stream, doneCh, seq, captureAudio.rate, captureAudio.noiseFloor, true)
	go d.followTarget(seq)
	if escapeDone != nil {
		go d.watchDictationEscape(seq, escapeDone)
	}
	return Response{OK: true, Phase: "listening", Target: &target, Style: style}
}

func (d *Daemon) loadSessionConfigLocked() {
	if d.configPath == "" {
		return
	}
	d.sessionConfigGen++
	fresh, err := config.Load(d.configPath)
	if err != nil {
		d.configErr = fmt.Sprintf("invalid config (%s): %v", d.configPath, err)
		return
	}
	d.cfg = fresh
	d.configErr = ""
}

// rejectInvalidConfigLocked ends a picker preview, but leaves a dev lease
// alone when recording can't take over. It releases d.mu before cleanup.
func (d *Daemon) rejectInvalidConfigLocked() Response {
	errMsg := d.configErr
	d.lastError = errMsg
	var cleanup func()
	if d.phase == "preview" && d.previewOwner == nil {
		cleanup = d.endPreviewLocked()
		d.phase = "idle"
		d.advanceThemeSessionLocked(false)
	}
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	d.mu.Unlock()
	d.writeStateOrdered(gen, snap)
	if cleanup != nil {
		cleanup()
	}
	d.emitNotify("cantrip", errMsg)
	return Response{OK: false, Phase: snap.Phase, Error: errMsg}
}

func (d *Daemon) captureLoop(stream audio.CaptureStream, doneCh chan struct{}, seq uint64, rate int, noiseFloor float64, recordPCM bool) {
	defer close(doneCh)
	defer func() { _ = stream.Close() }()

	chunkBytes := max(64, (rate*2*32)/1000) // 32ms chunks (~31 Hz)
	// Reserve one byte for a split PCM16 sample without changing the recording reads.
	buf := make([]byte, chunkBytes+1)
	analyzer := audio.NewStreamAnalyzer()
	pendingBytes := 0
	for {
		n, err := io.ReadFull(stream, buf[1:])
		if n > 0 {
			chunk := buf[1 : n+1]
			analysisPCM := buf[1-pendingBytes : n+1]
			pendingBytes = len(analysisPCM) % 2
			frame := analyzer.Analyze(analysisPCM[:len(analysisPCM)-pendingBytes], rate, noiseFloor)
			if pendingBytes != 0 {
				buf[0] = analysisPCM[len(analysisPCM)-1]
			}

			d.mu.Lock()
			active := d.phase == "listening" || d.phase == "preview"
			if !active || d.sessionSeq != seq || d.capture != stream {
				d.mu.Unlock()
				return
			}
			if recordPCM {
				d.pcm = append(d.pcm, chunk...)
			}
			if d.overlayActive {
				d.sendFrameLocked("listening", frame.Level, frame.Bands[:], frame.Wave[:])
			}
			d.mu.Unlock()
		}
		if err != nil {
			d.handleUnexpectedCaptureEnd(stream, seq, err)
			return
		}
	}
}

func (d *Daemon) handleUnexpectedCaptureEnd(stream audio.CaptureStream, seq uint64, readErr error) {
	d.mu.Lock()
	active := (d.phase == "listening" || d.phase == "preview") && d.sessionSeq == seq && d.capture == stream
	if !active {
		d.mu.Unlock()
		return
	}
	wasListening := d.phase == "listening"
	d.capture = nil
	d.captureDone = nil
	if wasListening && d.releaseDictationEscapeLocked() {
		// The capture loop owns stream cleanup here; don't wait on its own doneCh.
		d.cancelLocked()
		return
	}
	errMsg := fmt.Sprintf("audio capture ended unexpectedly: %v", readErr)
	owner := d.previewOwner
	if owner != nil {
		owner.captureError = errMsg
	}
	var cleanup func()
	if !wasListening {
		cleanup = d.endPreviewLocked()
	} else {
		d.sendFrameLocked("idle", 0, nil, nil)
	}
	d.phase = "idle"
	d.advanceThemeSessionLocked(owner != nil)
	d.lastError = errMsg
	sounds := d.cfg.Sounds
	gen := d.nextStateGenLocked()
	snap := d.snapshotUnlocked()
	d.mu.Unlock()
	if cleanup != nil {
		cleanup()
	}

	fmt.Fprintf(os.Stderr, "[cantrip] %s\n", errMsg)
	d.writeStateOrdered(gen, snap)
	if wasListening {
		if d.cueFn != nil {
			d.cueFn("error", sounds)
		}
		d.emitNotify("cantrip", errMsg)
	}
}

func (d *Daemon) Cancel() Response {
	d.mu.Lock()
	if d.phase == "idle" || d.phase == "stopped" {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: true, Phase: phase}
	}
	if d.previewOwner != nil {
		d.mu.Unlock()
		return Response{OK: false, Phase: "preview", Note: "development preview is owned by its client"}
	}
	// If delivery already won the single-lock transition, Cancel cannot undo it.
	if d.phase == "pasting" {
		d.mu.Unlock()
		return Response{OK: false, Phase: "pasting", Note: "already pasting"}
	}
	return d.cancelLocked()
}

// cancelLocked releases d.mu before waiting for capture cleanup.
func (d *Daemon) cancelLocked() Response {
	d.releaseDictationEscapeLocked()
	d.canceled = true
	// Cancel in-flight transcription before capture or overlay cleanup.
	if d.transcribeCancel != nil {
		d.transcribeCancel()
		d.transcribeCancel = nil
	}
	stream, doneCh := d.capture, d.captureDone
	var cleanup func()
	if d.phase == "preview" {
		cleanup = d.endPreviewLocked()
	} else {
		d.sendFrameLocked("idle", 0, nil, nil)
	}
	d.capture, d.captureDone = nil, nil
	d.phase = "idle"
	d.advanceThemeSessionLocked(false)
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	d.mu.Unlock()

	if cleanup != nil {
		cleanup()
	} else {
		stopCapture(stream, doneCh)
	}
	d.writeStateOrdered(gen, snap)
	return Response{OK: true, Phase: "idle", Canceled: true}
}

type stopDestination struct {
	destination platform.Destination
	err         error
}

// stopTail gives audio in the capture pipeline time to reach the daemon.
const stopTail = 200 * time.Millisecond

// minSpeechSeconds is the shortest audio the Mac speech model accepts. After trimming,
// anything shorter is a key click or a tap, not a word.
const minSpeechSeconds = 0.3

func (d *Daemon) Stop() Response {
	d.mu.Lock()
	if d.phase != "listening" {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: false, Phase: phase, Note: "not listening"}
	}
	tailEnd := time.Now().Add(stopTail)
	seq := d.sessionSeq
	preTailPCMBytes := len(d.pcm)
	cfg := d.cfg
	captureAudio := d.recordingAudio
	// A reload can disable cleanup, but cannot opt this recording in or redirect it.
	cleanup := d.recordingCleanup
	cleanup.config.Enabled = cleanup.config.Enabled && cfg.PostProcess.Enabled
	d.mu.Unlock()

	// Sample focus now, in parallel with the tail. A slow query must not extend capture.
	var delivery stopDestination
	var focused chan stopDestination
	if query := d.destinationFn; query != nil {
		focused = make(chan stopDestination, 1)
		focusCtx, cancelFocus := context.WithDeadline(context.Background(), tailEnd)
		defer cancelFocus()
		go func() {
			dest, err := query(focusCtx)
			focused <- stopDestination{dest, err}
		}()
	}
	time.Sleep(time.Until(tailEnd))
	if focused != nil {
		select {
		case delivery = <-focused:
		default:
			delivery.err = errors.New("could not identify the focused window before the audio tail ended")
		}
	}

	d.mu.Lock()
	if d.phase != "listening" || d.sessionSeq != seq {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: false, Phase: phase, Note: "not listening"}
	}
	if d.releaseDictationEscapeLocked() {
		return d.cancelLocked()
	}
	// Snap the glow off before transcription begins.
	d.sendFrameLocked("idle", 0, nil, nil)
	d.phase = "transcribing"
	d.advanceThemeSessionLocked(false)
	txSeq := d.sessionSeq
	txCtx, txCancel := context.WithCancel(context.Background())
	stream := d.capture
	doneCh := d.captureDone
	pcm := d.pcm
	d.pcm = nil
	d.capture = nil
	d.captureDone = nil
	d.transcribeCancel = txCancel
	gen := d.nextStateGenLocked()
	snap := d.snapshotUnlocked()
	d.mu.Unlock()

	d.cueFn("stop", cfg.Sounds)
	d.writeStateOrdered(gen, snap)
	stopCapture(stream, doneCh)

	d.mu.Lock()
	stale := d.canceled || d.sessionSeq != txSeq
	d.mu.Unlock()

	if stale {
		txCancel()
		d.setIdleForSeq(txSeq)
		return Response{OK: true, Phase: "idle", Canceled: true}
	}

	rate := captureAudio.rate
	dur := float64(preTailPCMBytes) / float64(rate*2)
	if dur < captureAudio.minSeconds {
		txCancel()
		d.setIdleForSeq(txSeq)
		return Response{OK: true, Phase: "idle", Skipped: "too_short"}
	}

	trimmed := audio.TrimSilence(pcm, rate, captureAudio.noiseFloor, 120, 400)
	if len(trimmed) == 0 {
		txCancel()
		d.setIdleForSeq(txSeq)
		return Response{OK: true, Phase: "idle", Skipped: "silence"}
	}

	trimmedDur := float64(len(trimmed)) / float64(rate*2)
	if trimmedDur < minSpeechSeconds {
		txCancel()
		d.setIdleForSeq(txSeq)
		return Response{OK: true, Phase: "idle", Skipped: "too_short"}
	}

	go func() {
		d.finishTranscription(txCtx, txCancel, txSeq, audio.EncodeWAV(trimmed, rate), cfg, cleanup, "", delivery)
	}()
	return Response{OK: true, Phase: "transcribing", DurationSec: float64(int(trimmedDur*100)) / 100}
}

func (d *Daemon) Retry() Response {
	d.mu.Lock()
	if d.phase != "idle" {
		phase := d.phase
		d.mu.Unlock()
		return Response{OK: false, Phase: phase, Note: "already active"}
	}
	entries, err := listRecordings(d.recordingsDir)
	if err != nil {
		d.mu.Unlock()
		return Response{OK: false, Phase: "idle", Error: fmt.Sprintf("list recordings: %v", err)}
	}
	var newest os.DirEntry
	for _, entry := range slices.Backward(entries) {
		if strings.HasSuffix(entry.Name(), pendingRecordingSuffix) {
			newest = entry
			break
		}
	}
	if newest == nil {
		d.mu.Unlock()
		return Response{OK: false, Phase: "idle", Note: "no unresolved recording to retry"}
	}
	path := filepath.Join(d.recordingsDir, newest.Name())
	wav, err := os.ReadFile(path)
	if err != nil {
		d.mu.Unlock()
		return Response{OK: false, Phase: "idle", Error: fmt.Sprintf("read unresolved recording: %v", err)}
	}
	duration, ok := audio.RecordedWAVDuration(wav)
	if !ok {
		d.mu.Unlock()
		return Response{OK: false, Phase: "idle", Error: fmt.Sprintf("invalid recording WAV: %s", newest.Name())}
	}
	d.loadSessionConfigLocked()
	if d.configErr != "" {
		return d.rejectInvalidConfigLocked()
	}

	d.advanceThemeSessionLocked(false)
	seq := d.sessionSeq
	ctx, cancel := context.WithCancel(context.Background())
	d.transcribeCancel = cancel
	d.canceled = false
	d.phase = "transcribing"
	d.lastError = ""
	cfg := d.cfg
	gen := d.nextStateGenLocked()
	snap := d.snapshotUnlocked()
	d.mu.Unlock()

	d.writeStateOrdered(gen, snap)
	go func() {
		if d.cueFn != nil {
			d.cueFn("stop", cfg.Sounds)
		}
		d.finishTranscription(ctx, cancel, seq, wav, cfg, cleanupSettings{cfg.PostProcess, cfg.Vocabulary}, path, stopDestination{})
	}()
	return Response{OK: true, Phase: "transcribing", DurationSec: float64(int(duration*100)) / 100}
}

func (d *Daemon) CopyLastText() Response {
	// Leave time for the failure response before SendCommand's deadline.
	ctx, cancel := context.WithTimeout(context.Background(), clipboardCopyTimeout)
	defer cancel()
	d.mu.Lock()
	text, phase := d.lastText, d.phase
	d.mu.Unlock()
	if strings.TrimSpace(text) == "" {
		return Response{OK: false, Phase: phase, Note: "no successful dictation to copy"}
	}
	if err := d.copyFn(ctx, text); err != nil {
		return Response{OK: false, Phase: phase, Error: "could not copy last successful text to the clipboard"}
	}
	return Response{OK: true, Phase: phase}
}

func (d *Daemon) finishTranscription(ctx context.Context, cancel context.CancelFunc, seq uint64, wavBytes []byte, cfg config.Config, cleanup cleanupSettings, retryPath string, delivery stopDestination) {
	tTotal := time.Now()
	defer func() {
		cancel()
		d.setIdleForSeq(seq)
		if d.onTranscribeDone != nil {
			d.onTranscribeDone()
		}
	}()

	tASR := time.Now()
	result, err := d.transcribeRouteFn(ctx, wavBytes, cfg)
	text := result.Text
	if err == nil && result.Fallback {
		fmt.Fprintf(os.Stderr, "[cantrip] asr failover -> %s\n", result.Kind)
	}
	asrMs := time.Since(tASR).Milliseconds()
	var keptHint string
	if retryPath != "" {
		keptHint = fmt.Sprintf("Newest unresolved WAV kept in %s. Run cantrip retry, or move or erase that WAV while idle to unblock older recordings.", d.recordingsDir)
	}
	if err != nil || strings.TrimSpace(text) == "" {
		errMsg := "ASR returned blank text"
		if err != nil {
			errMsg = "ASR error: " + asr.TranscriptionErrorSummary(err)
		}
		d.mu.Lock()
		if ctx.Err() != nil || d.canceled || d.sessionSeq != seq {
			d.mu.Unlock()
			return
		}
		// Save before releasing the session lock: Cancel must not win after the stale
		// check, and a new Retry must see the completed file once we become idle.
		if retryPath != "" {
			errMsg += ". " + keptHint
		} else {
			saved, warning := d.retainRecording(seq, wavBytes, false)
			if saved {
				errMsg = "Recording saved, run cantrip retry. " + errMsg
			}
			if warning != "" {
				errMsg += ". " + warning
			}
		}
		d.lastError = errMsg
		d.transcribeCancel = nil
		d.phase = "idle"
		gen := d.nextStateGenLocked()
		snap := d.snapshotUnlocked()
		d.mu.Unlock()

		d.writeStateOrdered(gen, snap)
		d.notifyTranscriptionError(errMsg, cfg.Sounds)
		return
	}
	var llmMs int64
	var ppWarn, cleanupStatus string // The warning notifies once; the status stays in last_error.
	var outage *config.PostProcessConfig
	if cleanup.config.Enabled {
		d.mu.Lock()
		stale := ctx.Err() != nil || d.canceled || d.sessionSeq != seq
		degraded := d.cleanupDegradedLocked(cleanup.config)
		d.mu.Unlock()
		if stale {
			return
		}
		if degraded {
			cleanupStatus = cleanupUnavailable
		} else {
			run := d.postprocessFn
			if run == nil {
				run = postprocess.Run
			}
			tLLM := time.Now()
			cleaned, ppErr := run(ctx, text, cleanup.config, cleanup.vocabulary)
			llmMs = time.Since(tLLM).Milliseconds()
			switch {
			case ppErr == nil && strings.TrimSpace(cleaned) != "":
				text = cleaned
			case errors.Is(ppErr, postprocess.ErrUnavailable):
				outage = &cleanup.config
				cleanupStatus = cleanupUnavailable
				ppWarn = cleanupUnavailable + " Dictations will skip it until it works again."
			default:
				ppWarn = "postprocess failed (used raw ASR)"
				cleanupStatus = ppWarn
			}
		}
	}

	// Single atomic cancel-vs-commit transition under d.mu before delivery.
	totalMs := time.Since(tTotal).Milliseconds()
	d.mu.Lock()
	if ctx.Err() != nil || d.canceled || d.sessionSeq != seq {
		d.mu.Unlock()
		return
	}
	var recordingWarning string
	if retryPath == "" {
		_, recordingWarning = d.retainRecording(seq, wavBytes, true)
	}
	d.lastText = text
	if outage != nil {
		d.cleanupOutage = outage
	}
	d.lastError = strings.TrimSpace(cleanupStatus + " " + recordingWarning)
	d.lastASRKind = result.Kind
	d.lastASRFallback = result.Fallback
	d.lastLatencyMs = totalMs
	d.lastASRLatencyMs = asrMs
	d.lastLLMLatencyMs = llmMs
	d.phase = "pasting"
	gen := d.nextStateGenLocked()
	snap := d.snapshotUnlocked()
	d.mu.Unlock()

	d.writeStateOrdered(gen, snap)
	if ppWarn != "" {
		fmt.Fprintf(os.Stderr, "[cantrip] %s\n", ppWarn)
		d.emitNotify("cantrip", ppWarn)
	}
	if retryPath == "" {
		err := delivery.err
		if err == nil {
			var restored <-chan error
			restored, err = d.pasteFn(text, cfg.PasteMode, delivery.destination)
			if restored != nil {
				go func() {
					if err, ok := <-restored; !ok {
						fmt.Fprintln(os.Stderr, "[cantrip] clipboard restoration skipped: selection no longer matched the write")
					} else if err != nil {
						msg := fmt.Sprintf("Clipboard restoration: %v", err)
						fmt.Fprintf(os.Stderr, "[cantrip] %s\n", msg)
						d.emitNotify("cantrip", msg)
					}
				}()
			}
		}
		msg := recordingWarning
		if err != nil {
			msg = strings.TrimSpace(fmt.Sprintf("Automatic delivery: %v. Run cantrip copy for the full text. %s", err, recordingWarning))
			d.mu.Lock()
			d.lastError = msg
			d.mu.Unlock()
		} else {
			d.countDelivery()
		}
		if msg != "" {
			d.notifyTranscriptionError(msg, cfg.Sounds)
		}
		return
	}

	copyCtx, cancelCopy := context.WithTimeout(context.Background(), clipboardCopyTimeout)
	copyErr := d.copyFn(copyCtx, text)
	cancelCopy()
	var deliveryErr string
	if copyErr != nil {
		fmt.Fprintf(os.Stderr, "[cantrip] copy recovered text: %v\n", copyErr)
		deliveryErr = "Could not copy recovered text to the clipboard. " + keptHint
	} else {
		d.countDelivery()
		if err := resolveRecording(retryPath); err != nil {
			fmt.Fprintf(os.Stderr, "[cantrip] mark retried recording resolved: %v\n", err)
			deliveryErr = fmt.Sprintf("Recovered dictation copied to the clipboard, but Cantrip could not mark the WAV as resolved. Inspect %s while idle.", d.recordingsDir)
		}
	}
	if deliveryErr != "" {
		d.mu.Lock()
		d.lastError = deliveryErr
		d.mu.Unlock()
		d.notifyTranscriptionError(deliveryErr, cfg.Sounds)
		return
	}
	d.emitNotify("cantrip", "Recovered dictation copied to the clipboard; audio kept as a .wav.saved file")
}

// The change to idle that follows publishes the count.
func (d *Daemon) countDelivery() {
	d.mu.Lock()
	d.deliveries++
	d.mu.Unlock()
}

// retainRecording is called with d.mu held when an original dictation commits.
func (d *Daemon) retainRecording(seq uint64, wav []byte, resolved bool) (bool, string) {
	saved, err := saveRecording(d.recordingsDir, seq, wav, resolved)
	if err == nil {
		return saved, ""
	}
	if saved {
		fmt.Fprintf(os.Stderr, "[cantrip] prune recordings: %v\n", err)
		return true, "Cantrip could not prune old recordings."
	}
	fmt.Fprintf(os.Stderr, "[cantrip] save recording: %v\n", err)
	return false, "Cantrip could not save the recording."
}

func (d *Daemon) notifyTranscriptionError(errMsg string, sounds bool) {
	fmt.Fprintf(os.Stderr, "[cantrip] %s\n", errMsg)
	if d.cueFn != nil {
		d.cueFn("error", sounds)
	}
	d.emitNotify("cantrip", errMsg)
}

func (d *Daemon) setIdleForSeq(seq uint64) {
	d.mu.Lock()
	if d.sessionSeq != seq || d.phase == "stopped" || d.phase == "idle" {
		d.mu.Unlock()
		return
	}
	d.transcribeCancel = nil
	d.phase = "idle"
	gen := d.nextStateGenLocked()
	snap := d.snapshotUnlocked()
	d.mu.Unlock()
	d.writeStateOrdered(gen, snap)
}

func stopCapture(stream audio.CaptureStream, doneCh chan struct{}) {
	if stream != nil {
		stream.Stop()
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(1 * time.Second):
			if stream != nil {
				_ = stream.Close()
			}
		}
	}
}

func (d *Daemon) HandleCommand(cmd string) Response {
	switch cmd {
	case "toggle":
		d.mu.Lock()
		cur := d.phase
		d.mu.Unlock()
		if cur == "idle" || cur == "preview" {
			return d.Start()
		}
		return d.Stop()
	case "preview_start":
		return d.StartPreview()
	case "preview_stop":
		return d.StopPreview()
	case "preview_toggle":
		d.mu.Lock()
		cur := d.phase
		d.mu.Unlock()
		if cur == "preview" {
			return d.StopPreview()
		}
		return d.StartPreview()
	case "start":
		return d.Start()
	case "stop":
		return d.Stop()
	case "retry":
		return d.Retry()
	case "copy":
		return d.CopyLastText()
	case "cancel":
		return d.Cancel()
	case "status":
		d.mu.Lock()
		snap := d.snapshotUnlocked()
		d.mu.Unlock()
		return Response{OK: true, Phase: snap.Phase, State: &snap}
	case "theme_roots":
		roots := d.themeRoots()
		d.mu.Lock()
		snap := d.snapshotUnlocked()
		d.mu.Unlock()
		return Response{OK: true, ThemeRoots: &roots, State: &snap}
	case "reload":
		return d.reload()
	default:
		if args, ok := strings.CutPrefix(cmd, "preview_stop_if "); ok {
			return d.stopPreviewCommand(args)
		}
		return Response{OK: false, Error: fmt.Sprintf("unknown command: %q", cmd)}
	}
}

func (d *Daemon) ServeForever() error {
	if d.statePath != "" {
		if err := platform.ValidateSocketPath(d.statePath); err != nil {
			return fmt.Errorf("unsafe state file path %s: %w", d.statePath, err)
		}
	}
	if err := platform.ValidateSocketPath(d.sockPath); err != nil {
		return fmt.Errorf("unsafe daemon socket path %s: %w", d.sockPath, err)
	}
	if v, ok := d.overlay.(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			return fmt.Errorf("unsafe overlay socket directory: %w", err)
		}
	}
	lock, err := platform.AcquireDaemonLock(d.sockPath)
	if err != nil {
		return err
	}
	defer lock.Close()

	ln, err := platform.ListenUnixSecure(d.sockPath)
	if err != nil {
		return err
	}

	// A rejected second daemon must not change the shortcut in Hyprland or the Mac app.
	if d.configErr == "" && d.syncBindingFn != nil {
		err := d.syncBindingFn(d.cfg.Hotkey)
		// The Mac app also reads the shortcut from the daemon at startup, so a late answer is not a failure.
		if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			d.hotkeyErr = fmt.Sprintf("hotkey binding is not active: %v", err)
			fmt.Fprintf(os.Stderr, "[cantrip] %s\n", d.hotkeyErr)
		}
	}

	d.mu.Lock()
	d.overlayQueue = overlay.NewQueue(d.overlay)
	d.overlay = d.overlayQueue
	d.restoreConfiguredThemeLocked()
	d.mu.Unlock()
	// Publish initial state only AFTER exclusive daemon ownership and bind succeed.
	d.publishState()

	sigCtx, cancelSignal := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancelSignal()
	go func() {
		<-sigCtx.Done()
		_ = ln.Close()
	}()

	fmt.Printf("[cantrip] listening on %s\n", d.sockPath)
	defer d.finishServing()
	go d.watchCleanup(sigCtx, cleanupCheckInterval)
	if d.configPath != "" {
		go d.watchConfig(sigCtx, configPollInterval)
	}

	for {
		conn, err := ln.Accept()
		if err != nil {
			return nil
		}
		go d.serveConn(conn)
	}
}

func (d *Daemon) finishServing() {
	d.mu.Lock()
	d.releaseDictationEscapeLocked()
	stream, done := d.capture, d.captureDone
	var cleanup func()
	if d.phase == "preview" {
		cleanup = d.endPreviewLocked()
	} else {
		d.sendFrameLocked("idle", 0, nil, nil)
	}
	d.sessionSeq++
	d.phase = "stopped"
	if d.transcribeCancel != nil {
		d.transcribeCancel()
	}
	d.selectThemeLocked("horizon")
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	d.mu.Unlock()
	d.writeStateOrdered(gen, snap)
	if cleanup != nil {
		cleanup()
	} else {
		stopCapture(stream, done)
	}
	if d.overlayQueue != nil {
		d.overlayQueue.Close()
	}
	if d.closeOverlay != nil {
		d.closeOverlay()
	}
	_ = os.Remove(d.sockPath)

	// No new terminal replies can be registered once the phase is stopped.
	repliesDone := make(chan struct{})
	go func() {
		d.themeDevReplies.Wait()
		close(repliesDone)
	}()
	select {
	case <-repliesDone:
	case <-time.After(commandTimeout):
	}
}

func (d *Daemon) serveConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	reader := bufio.NewReaderSize(conn, 16<<10)
	line, err := reader.ReadSlice('\n')
	if err != nil && (!errors.Is(err, io.EOF) || len(line) == 0) {
		return
	}
	var req commandRequest
	if strings.HasPrefix(strings.TrimSpace(string(line)), "{") {
		if err := json.Unmarshal(line, &req); err != nil {
			_ = json.NewEncoder(conn).Encode(Response{Error: "invalid command request"})
			return
		}
	} else {
		req.Command = strings.TrimSpace(string(line))
	}
	if req.Command == "theme_dev" {
		d.serveThemeDev(conn, reader, req.Dev)
		return
	}
	_ = json.NewEncoder(conn).Encode(d.HandleCommand(req.Command))
}

const (
	commandTimeout       = 4 * time.Second
	clipboardCopyTimeout = commandTimeout - time.Second
)

func SendCommand(sockPath, cmd string) (Response, error) {
	return sendCommand(sockPath, cmd, commandTimeout)
}

// QueryThemeStatus is best-effort catalog metadata, never a renderer probe.
func QueryThemeStatus(sockPath string) (Response, error) {
	return sendCommand(sockPath, "theme_roots", 150*time.Millisecond)
}

func sendCommand(sockPath, cmd string, timeout time.Duration) (Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	conn, err := dialDaemon(ctx, sockPath)
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if err := json.NewEncoder(conn).Encode(commandRequest{Command: cmd}); err != nil {
		return Response{}, err
	}
	var res Response
	if err := json.NewDecoder(conn).Decode(&res); err != nil {
		return Response{}, err
	}
	return res, nil
}

func dialDaemon(ctx context.Context, sockPath string) (net.Conn, error) {
	if err := platform.ValidateSocketPath(sockPath); err != nil {
		return nil, fmt.Errorf("unsafe daemon socket path: %w", err)
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	return dialer.DialContext(ctx, "unix", sockPath)
}
