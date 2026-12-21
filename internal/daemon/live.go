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
	d.mu.Lock()
	bound := d.cfg.Hotkey
	d.mu.Unlock()
	applied := statFile(d.configPath)
	pending := applied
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
// An invalid edit keeps the running settings; the error goes to status and a notification.
// It returns the shortcut that is now bound.
func (d *Daemon) applyConfigEdit(bound string) string {
	d.reload()
	d.mu.Lock()
	hotkey, configErr := d.cfg.Hotkey, d.configErr
	d.mu.Unlock()
	if configErr != "" {
		d.emitNotify("cantrip", configErr)
		return bound
	}
	if hotkey == bound || d.syncBindingFn == nil {
		return bound
	}
	if err := d.syncBindingFn(hotkey); err != nil {
		d.emitNotify("cantrip", fmt.Sprintf("saved hotkey %s, but it is not active: %v", hotkey, err))
		return bound
	}
	return hotkey
}

// followTarget keeps the glow on the focused window while dictation listens. That window
// receives the text at Stop, so the glow follows it when it moves or when focus changes.
func (d *Daemon) followTarget(seq uint64, mode string) {
	interval := d.targetInterval
	if interval <= 0 {
		interval = targetPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		next := d.currentTarget(mode)
		d.mu.Lock()
		if d.phase != "listening" || d.sessionSeq != seq {
			d.mu.Unlock()
			return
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
