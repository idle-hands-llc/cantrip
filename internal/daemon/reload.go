package daemon

import (
	"fmt"

	"github.com/idle-hands-llc/cantrip/internal/config"
)

func (d *Daemon) reload() Response {
	d.reloadMu.Lock()
	d.mu.Lock()
	configGen := d.sessionConfigGen
	d.mu.Unlock()
	load := d.loadConfigFn
	if load == nil {
		load = config.Load
	}
	fresh, err := load(d.configPath)

	d.mu.Lock()
	if err == nil && d.phase != "stopped" && d.sessionConfigGen != configGen {
		configGen = d.sessionConfigGen
		d.mu.Unlock()
		fresh, err = load(d.configPath)
		d.mu.Lock()
	}
	superseded := d.sessionConfigGen != configGen
	if err != nil {
		errMsg := fmt.Sprintf("invalid config (%s): %v", d.configPath, err)
		// Report the read error without marking a newer session's config invalid.
		if superseded || d.phase == "stopped" {
			d.mu.Unlock()
			d.reloadMu.Unlock()
			return Response{Error: errMsg}
		}
		if d.lastError == "" || d.lastError == d.configErr {
			d.lastError = errMsg
		}
		d.configErr = errMsg
		gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
		d.mu.Unlock()
		d.reloadMu.Unlock()
		d.writeStateOrdered(gen, snap)
		return Response{Error: errMsg}
	}
	if d.phase == "stopped" {
		d.mu.Unlock()
		d.reloadMu.Unlock()
		return Response{Error: "daemon is stopping"}
	}
	if superseded {
		snap := d.snapshotUnlocked()
		d.mu.Unlock()
		d.reloadMu.Unlock()
		return Response{Error: "session loaded configuration during reload; retry reload", Phase: snap.Phase, State: &snap}
	}
	if d.lastError == d.configErr {
		d.lastError = ""
	}
	targetChanged := fresh.GlowTarget != d.cfg.GlowTarget
	d.cfg, d.configErr = fresh, ""
	var retarget bool
	var seq, targetGen uint64
	if d.previewOwner == nil {
		d.restoreConfiguredThemeLocked()
		if d.overlayActive {
			d.sendFrameLocked("listening", d.overlayLevel, d.overlayBands, d.overlayWave)
		}
		if d.phase == "preview" && targetChanged {
			d.targetGen++
			seq, targetGen, retarget = d.sessionSeq, d.targetGen, true
		}
	}
	gen, snap := d.nextStateGenLocked(), d.snapshotUnlocked()
	d.mu.Unlock()
	d.reloadMu.Unlock()
	d.writeStateOrdered(gen, snap)
	if fresh.GlowStyle == config.NoGlow && snap.PreviewOwner == "picker" {
		d.StopPreview()
		return d.HandleCommand("status")
	}
	if retarget {
		d.refreshPreviewTarget(fresh.GlowTarget, seq, targetGen)
		return d.HandleCommand("status")
	}
	return Response{OK: true, Phase: snap.Phase, State: &snap}
}
