package daemon

import "time"

type dictationEscapeLease interface {
	Canceled() bool
	// Release revokes this take's marker, returning true only if the marker was already missing.
	Release() bool
}

func (d *Daemon) releaseDictationEscapeLocked() bool {
	if d.dictationEscape == nil {
		return false
	}
	close(d.escapeDone)
	canceled := d.dictationEscape.Release()
	d.dictationEscape = nil
	d.escapeDone = nil
	return canceled
}

func (d *Daemon) watchDictationEscape(seq uint64, done <-chan struct{}) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			d.mu.Lock()
			if d.phase != "listening" || d.sessionSeq != seq || d.dictationEscape == nil {
				d.mu.Unlock()
				return
			}
			if d.dictationEscape.Canceled() {
				d.cancelLocked()
				return
			}
			d.mu.Unlock()
		}
	}
}
