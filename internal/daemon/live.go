package daemon

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

const (
	// configPollInterval is how often the daemon looks for a saved config edit.
	configPollInterval = time.Second
	// targetPollInterval is how often dictation re-reads the focused window.
	targetPollInterval = 100 * time.Millisecond
)

type fileStamp struct {
	modTime int64
	size    int64
	exists  bool
}

func statFile(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{info.ModTime().UnixNano(), info.Size(), true}
}

// watchConfig applies edits saved to config.toml in any editor, as `cantrip config` does.
// It waits until the file looks the same on two polls so it does not read a half-written save.
func (d *Daemon) watchConfig(ctx context.Context, interval time.Duration) {
	bound := d.startHotkey // A dictation can load a newer config before this runs.
	applied, pending := d.configStamp, d.configStamp
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		now := statFile(d.configPath)
		if now == applied || now != pending {
			pending = now
			continue
		}
		applied = now
		bound = d.applyConfigEdit(bound)
	}
}

// applyConfigEdit reloads the saved config and moves the global shortcut if it changed.
// An invalid edit keeps the running settings and shows a notification.
// It returns the shortcut that is now bound, or "" when that is unknown.
func (d *Daemon) applyConfigEdit(bound string) string {
	d.mu.Lock()
	loaded := d.cfg.Hotkey
	d.mu.Unlock()
	d.reload()
	d.mu.Lock()
	hotkey, configErr := d.cfg.Hotkey, d.configErr
	d.mu.Unlock()
	if configErr != "" {
		d.emitNotify("cantrip", configErr)
		return bound
	}
	// `cantrip config set` binds and reloads by itself, so a different loaded hotkey means bound is out of date.
	if hotkey == bound && loaded == bound || d.syncBindingFn == nil {
		return bound
	}
	var bindingErr string
	if err := d.syncBindingFn(hotkey); err != nil {
		bindingErr = fmt.Sprintf("saved hotkey %s, but it is not active: %v", hotkey, err)
	}
	d.mu.Lock()
	changed := d.hotkeyErr != bindingErr
	d.hotkeyErr = bindingErr
	d.mu.Unlock()
	if changed {
		d.publishState()
	}
	if bindingErr != "" {
		d.emitNotify("cantrip", bindingErr)
		return "" // A failed sync can leave either shortcut, so sync again after the next save.
	}
	return hotkey
}

// followTarget keeps the glow on the focused window, or monitor, while dictation listens.
// That window receives the text at Stop, so the glow follows it when it moves or when focus
// changes. It reads glow_target each time so a saved edit applies mid-dictation.
func (d *Daemon) followTarget(seq uint64) {
	interval := d.targetInterval
	if interval <= 0 {
		interval = targetPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		d.mu.Lock()
		mode, live := d.cfg.GlowTarget, d.phase == "listening" && d.sessionSeq == seq
		d.mu.Unlock()
		if !live {
			return
		}
		next := d.currentTarget(mode)
		d.mu.Lock()
		if d.phase != "listening" || d.sessionSeq != seq {
			d.mu.Unlock()
			return
		}
		if mode != d.cfg.GlowTarget { // A reload changed it during the lookup.
			d.mu.Unlock()
			continue
		}
		// A window lookup can fail briefly, for example mid-drag. Keep the last window rather than
		// flashing the whole monitor.
		lookupFailed := mode == "window" && next.Rect == nil && d.target.Rect != nil
		if !lookupFailed && !sameTarget(next, d.target) {
			d.target = next
			if d.overlayActive {
				d.sendFrameLocked("listening", d.overlayLevel, d.overlayBands, d.overlayWave)
			}
		}
		d.mu.Unlock()
	}
}

func sameTarget(a, b platform.Target) bool {
	return a.Monitor == b.Monitor && a.Radius == b.Radius && slices.Equal(a.Rect, b.Rect)
}
