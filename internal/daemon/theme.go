package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/overlay"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

// ThemeRoots is for equality checks only. Never open paths from another peer.
type ThemeRoots struct {
	Sources string `json:"themes_dir"`
	Cache   string `json:"themes_cache_dir"`
}

func (d *Daemon) themeRoots() ThemeRoots {
	return ThemeRoots{Sources: d.themeStore.Sources, Cache: d.themeStore.Cache}
}

type themeRequest struct {
	id      string
	seq     uint64
	dev     bool
	cancel  context.CancelFunc
	recheck bool // A selection during ordinary preparation must revalidate its source.
}

func (d *Daemon) restoreConfiguredThemeLocked() { d.selectThemeLocked(d.cfg.GlowStyle) }

func (d *Daemon) advanceThemeSessionLocked(restoreConfigured bool) {
	d.sessionSeq++
	// An interrupted ordinary check must not leave a retained shader unchecked.
	if req := d.themeRequest; restoreConfigured || (req != nil && !req.dev && d.themeArtifact != nil) {
		d.restoreConfiguredThemeLocked()
		return
	}
	d.stopThemeWorkLocked()
}

func (d *Daemon) selectThemeLocked(id string) {
	if pending := d.themeRequest; pending != nil && pending.id == id && pending.seq == d.sessionSeq {
		if !pending.dev {
			pending.recheck = true
		}
		return
	}
	d.stopThemeWorkLocked()
	// Keep a matching prepared shader visible while the new request revalidates it.
	if d.themeID != id {
		d.clearThemeArtifactLocked()
	}
	d.themeError = ""
	slug, custom := themes.CustomSlug(id)
	if !custom {
		d.style, d.themeID = id, ""
		return
	}
	d.themeID = id
	ctx, cancel := context.WithCancel(context.Background())
	req := &themeRequest{id: id, seq: d.sessionSeq, dev: d.previewOwner != nil, cancel: cancel}
	d.themeRequest = req
	go d.refreshTheme(ctx, req, slug)
}

func (d *Daemon) clearThemeArtifactLocked() {
	if d.themeArtifact != nil {
		_ = d.themeArtifact.Close()
		d.themeArtifact = nil
	}
	d.style = "horizon"
}

func (d *Daemon) stopThemeWorkLocked() {
	if d.themeRequest != nil {
		d.themeRequest.cancel()
		d.themeRequest = nil
	}
}

const devPollPeriod = 200 * time.Millisecond

func (d *Daemon) refreshTheme(ctx context.Context, req *themeRequest, slug string) {
	if !req.dev {
		for ctx.Err() == nil {
			revision, err := d.sourceRevision(slug)
			var artifact *themes.Artifact
			if err == nil {
				artifact, err = d.prepareTheme(ctx, slug, revision.digest)
			}
			for {
				current, _ := d.sourceRevision(slug)
				if current != revision || errors.Is(err, themes.ErrSourceChanged) {
					if artifact != nil {
						_ = artifact.Close()
					}
					break // Prepare the latest revision instead of publishing an obsolete result.
				}
				if d.applyTheme(req, artifact, err) {
					return
				}
			}
		}
		return
	}
	// Hash the bounded source rather than relying on timestamps (editors can
	// replace files or preserve mtime). Never retry an identical failed save.
	var last sourceRevision
	haveLast := false
	ticker := time.NewTicker(devPollPeriod)
	defer ticker.Stop()
	for ctx.Err() == nil {
		revision, err := d.sourceRevision(slug)
		if !haveLast || revision != last {
			last, haveLast = revision, true
			var artifact *themes.Artifact
			if err == nil {
				artifact, err = d.prepareTheme(ctx, slug, revision.digest)
				current, _ := d.sourceRevision(slug)
				if current != revision || errors.Is(err, themes.ErrSourceChanged) {
					// An edit arrived during compilation. Wait for the next poll
					// instead of publishing anything about the superseded save.
					if artifact != nil {
						_ = artifact.Close()
					}
					haveLast = false
				}
			}
			if haveLast {
				d.applyTheme(req, artifact, err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type sourceRevision struct {
	digest [32]byte
	error  string
}

func (d *Daemon) sourceRevision(slug string) (sourceRevision, error) {
	digest, err := d.themeStore.SourceRevision(slug)
	if err != nil {
		return sourceRevision{error: err.Error()}, err
	}
	return sourceRevision{digest: digest}, nil
}

func (d *Daemon) prepareTheme(ctx context.Context, slug string, revision [32]byte) (*themes.Artifact, error) {
	if d.prepareThemeFn != nil {
		return d.prepareThemeFn(ctx, slug, revision)
	}
	// Also bound lock contention with another process preparing in this cache.
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return d.themeStore.PrepareRevision(ctx, themes.NativeTarget(), slug, revision)
}

// applyTheme consumes a result unless a newer selection requires revalidation.
func (d *Daemon) applyTheme(req *themeRequest, artifact *themes.Artifact, err error) bool {
	d.mu.Lock()
	if d.themeRequest != req || d.sessionSeq != req.seq {
		d.mu.Unlock()
		if artifact != nil {
			_ = artifact.Close()
		}
		return true
	}
	if req.recheck {
		req.recheck = false
		d.mu.Unlock()
		return false
	}
	if !req.dev {
		d.stopThemeWorkLocked()
	}
	shaderChanged := err == nil
	if err == nil {
		if d.themeArtifact != nil {
			_ = d.themeArtifact.Close()
		}
		d.themeArtifact, d.style, d.themeError = artifact, req.id, ""
	} else {
		if !req.dev && d.themeArtifact != nil {
			d.clearThemeArtifactLocked()
			shaderChanged = true
		}
		detail, _, _ := strings.Cut(err.Error(), "\n")
		d.themeError = fmt.Sprintf("%s: %s; run `cantrip theme check %s`", req.id, detail, req.id)
	}
	if owner := d.previewOwner; owner != nil {
		owner.sendThemeResult(ThemeDevEvent{Style: req.id, Error: d.themeError})
	}
	if shaderChanged && d.overlayActive && (d.phase == "preview" || d.phase == "listening") {
		d.sendFrameLocked("listening", d.overlayLevel, d.overlayBands, d.overlayWave)
	}
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	d.mu.Unlock()
	d.writeStateOrdered(gen, snap)
	return true
}

func (d *Daemon) sendFrameLocked(state string, level float64, bands, wave []float64) {
	d.overlayActive = state != "idle"
	d.overlayLevel, d.overlayBands, d.overlayWave = level, bands, wave
	if d.overlayActive && d.style == config.NoGlow {
		if !d.glowShown {
			return
		}
		state = "idle" // The glow was turned off while it was on screen.
	}
	d.glowShown = state != "idle"
	msg := overlay.Message{
		State: state, Level: level, Monitor: d.target.Monitor, Rect: d.target.Rect,
		Radius: d.target.Radius, Style: d.style, Instant: state == "idle",
		Bands: bands, Wave: wave, Session: d.sessionSeq,
	}
	if state == "idle" {
		msg.Style = "horizon"
	} else {
		msg.Preview, _ = d.previewMetadataLocked()
		msg.SetShader(d.themeCacheIdentity, d.themeArtifact)
	}
	d.overlay.Send(msg)
}
