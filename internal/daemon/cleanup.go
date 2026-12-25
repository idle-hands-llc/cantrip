package daemon

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/postprocess"
)

const (
	cleanupCheckInterval = 30 * time.Second
	cleanupUnavailable   = "Text cleanup is unavailable, so Cantrip used the text as recognized."
)

// cleanupDegradedLocked compares settings so that an edit to them gets a fresh attempt.
func (d *Daemon) cleanupDegradedLocked(cfg config.PostProcessConfig) bool {
	return cfg.Enabled && d.cleanupOutage != nil && reflect.DeepEqual(*d.cleanupOutage, cfg)
}

// watchCleanup checks a failing cleanup service in the background, so dictations don't wait for it.
// It sends nothing while cleanup is working or off.
func (d *Daemon) watchCleanup(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		d.mu.Lock()
		outage := d.cleanupOutage
		current := d.cleanupDegradedLocked(d.cfg.PostProcess)
		d.mu.Unlock()
		if outage == nil {
			continue
		}
		if current {
			err := d.checkCleanupFn(ctx, *outage)
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, postprocess.ErrUnavailable) {
				continue
			}
		}
		// The service answered, or the settings changed.
		d.mu.Lock()
		if d.cleanupOutage != outage {
			d.mu.Unlock()
			continue
		}
		recovered := d.cleanupDegradedLocked(d.cfg.PostProcess)
		d.cleanupOutage = nil
		d.lastError = strings.TrimSpace(strings.TrimPrefix(d.lastError, cleanupUnavailable))
		d.mu.Unlock()
		d.publishState()
		if recovered {
			d.emitNotify("cantrip", "Text cleanup is working again.")
		}
	}
}
