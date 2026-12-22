package daemon

import (
	"context"
	"io"
	"strconv"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/audio"
)

func TestOrdinaryPreviewConditionalStop(t *testing.T) {
	newDaemon := func() *Daemon {
		d := themeTestDaemon(t, &stubOverlay{})
		var writers []*io.PipeWriter
		d.startCaptureFn = func(int) (audio.CaptureStream, error) {
			r, w := io.Pipe()
			writers = append(writers, w)
			return pipeCaptureStream{r}, nil
		}
		t.Cleanup(func() {
			d.mu.Lock()
			done := d.captureDone
			d.mu.Unlock()
			// Stop capture before closing the writers so cleanup does not simulate an unexpected EOF.
			d.StopPreview()
			d.Cancel()
			for _, w := range writers {
				_ = w.Close()
			}
			if done != nil {
				receive(t, done)
			}
		})
		return d
	}
	d := newDaemon()
	first := d.HandleCommand("preview_start").PreviewSession
	if first == nil || !first.Acquired {
		t.Fatalf("independent preview lacks acquisition: %+v", first)
	}
	refresh := d.HandleCommand("preview_start").PreviewSession
	if refresh == nil || refresh.Acquired || refresh.DaemonID != first.DaemonID || refresh.Session != first.Session {
		t.Fatalf("picker refresh does not describe the independent session: %+v", refresh)
	}
	stopCommand := func(owner *PreviewSession) string {
		t.Helper()
		if !owner.Acquired {
			t.Fatal("no proof of acquisition")
		}
		cmd, ok := PreviewStopCommand(owner.DaemonID, strconv.FormatUint(owner.Session, 10))
		if !ok {
			t.Fatalf("invalid ownership proof: %+v", owner)
		}
		return cmd
	}
	d.StopPreview()
	second := d.StartPreview().PreviewSession
	if second == nil || !second.Acquired || second.Session == first.Session {
		t.Fatalf("replacement preview: %+v", second)
	}
	if res := d.HandleCommand(stopCommand(first)); res.Phase != "preview" {
		t.Fatalf("delayed stop affected replacement: %+v", res)
	}
	other := newDaemon()
	if got := other.StartPreview().PreviewSession; got == nil || got.DaemonID == first.DaemonID {
		t.Fatalf("replacement daemon identity: %+v", got)
	}
	if res := other.HandleCommand(stopCommand(first)); res.Phase != "preview" {
		t.Fatalf("delayed stop affected replacement daemon: %+v", res)
	}
	if res := d.HandleCommand(stopCommand(second)); !res.OK || res.Phase != "idle" {
		t.Fatalf("current owner could not close preview: %+v", res)
	}
	d.overlayProbeFn = func(context.Context) error { return nil }
	client, done, dev := openThemeDevFixture(t, d, ThemeDevRequest{Style: "custom/tone", Sim: true, Target: "monitor", Roots: d.themeRoots()})
	if !dev.OK || dev.PreviewSession != nil {
		t.Fatalf("dev preview must not acquire ordinary ownership: %+v", dev)
	}
	if res := d.HandleCommand(stopCommand(second)); !res.OK || res.Phase != "preview" {
		t.Fatalf("delayed stop affected dev preview: %+v", res)
	}
	_ = client.Close()
	receive(t, done)
	third := d.StartPreview().PreviewSession
	if third == nil || !d.Start().OK {
		t.Fatal("could not preempt preview with dictation")
	}
	if res := d.HandleCommand(stopCommand(third)); res.Phase != "listening" {
		t.Fatalf("delayed stop affected dictation: %+v", res)
	}
}
