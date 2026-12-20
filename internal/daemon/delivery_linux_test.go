//go:build linux

package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/paste"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func TestStopDeliveryUsesFocusedWindowAtStop(t *testing.T) {
	const start = `{"address":"0x123","pid":100,"class":"editor","monitor":0,"at":[20,20],"size":[800,600]}`
	const stop = `{"address":"0x456","pid":100,"class":"editor","monitor":0,"at":[20,20],"size":[800,600]}`
	text := strings.Repeat("A full Unicode result café. ", 50) + "🎙"
	for _, tc := range []struct {
		name, atStop, afterStop, wantErr string
		stall                            bool
	}{
		{name: "switch while speaking", atStop: stop, afterStop: stop},
		{name: "switch after Stop", atStop: stop, afterStop: start, wantErr: "focused window changed"},
		{name: "no target at Stop", atStop: `{}`, afterStop: stop, wantErr: "focused window"},
		{name: "query stalls across tail", atStop: stop, afterStop: stop, wantErr: "focused window", stall: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("DELIVERY_TEST_DIR", dir)
			t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
			write := func(name, data string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(data), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("hyprctl", `#!/bin/sh
case "$1" in
    activewindow) /bin/cat "$DELIVERY_TEST_DIR/focus" ;;
    monitors) printf '[{"id":0,"name":"DP-1","width":1920,"height":1080}]\n' ;;
    *) printf '{}\n' ;;
esac
`, 0o700)
			write("wtype", "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$DELIVERY_TEST_DIR/keys\"\n", 0o700)
			write("focus", start, 0o600)

			d, done := newRetryTestDaemon(t)
			d.cfg.ASR.Mode = "remote" // No configured provider; recognition is faked.
			d.cfg.GlowTarget = "monitor"
			d.cfg.PasteMode = "wtype"
			d.destinationFn = platform.CurrentDestination
			d.pasteFn = paste.Insert
			var notice, copied string
			d.notifyFn = func(_, body string) { notice = body }
			d.copyFn = func(_ context.Context, value string) error { copied = value; return nil }
			allowRecognition := make(chan struct{})
			t.Cleanup(func() { d.Cancel() })
			d.transcribeRouteFn = func(ctx context.Context, _ []byte, _ config.Config) (asr.Result, error) {
				select {
				case <-allowRecognition:
					return asr.Result{Text: text}, nil
				case <-ctx.Done():
					return asr.Result{}, ctx.Err()
				}
			}
			reader, writer := io.Pipe()
			defer writer.Close()
			d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
			if res := d.Start(); !res.OK || res.Target.Monitor != "DP-1" || res.Target.Rect != nil {
				t.Fatalf("Start with monitor glow: %+v", res)
			}
			d.mu.Lock()
			d.pcm = synthSpeech(8000)
			d.mu.Unlock()
			write("focus", tc.atStop, 0o600)
			if tc.stall {
				started := make(chan struct{})
				release := make(chan struct{})
				finished := make(chan struct{})
				t.Cleanup(func() {
					close(release)
					select {
					case <-finished:
					case <-time.After(time.Second):
						t.Error("focus query did not finish after release")
					}
				})
				d.destinationFn = func(ctx context.Context) (platform.Destination, error) {
					defer close(finished)
					close(started)
					<-release // Simulate an IPC helper that hasn't returned even after cancellation.
					return platform.Destination{}, ctx.Err()
				}
				stopped := make(chan Response, 1)
				go func() { stopped <- d.Stop() }()
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("focus query did not start")
				}
				select {
				case res := <-stopped:
					if !res.OK || res.Phase != "transcribing" {
						t.Fatalf("Stop: %+v", res)
					}
				case <-time.After(time.Second):
					t.Fatal("Stop waited for stalled focus query")
				}
			} else if res := d.Stop(); !res.OK || res.Phase != "transcribing" {
				t.Fatalf("Stop: %+v", res)
			}
			write("focus", tc.afterStop, 0o600)
			close(allowRecognition)
			waitForRetryTestWorker(t, done)

			status := d.HandleCommand("status").State
			if status.LastText != text {
				t.Fatal("full dictation was not retained")
			}
			keys, err := os.ReadFile(filepath.Join(dir, "keys"))
			if tc.wantErr == "" {
				if notice != "" || status.LastError != "" || err != nil || string(keys) != "--\n"+text+"\n" {
					t.Fatalf("unchanged destination: notice=%q last error=%q key helper error=%v", notice, status.LastError, err)
				}
				return
			}
			if !os.IsNotExist(err) {
				t.Errorf("wtype ran or its output was unreadable: %v", err)
			}
			for _, msg := range []string{status.LastError, notice} {
				if !strings.Contains(msg, tc.wantErr) || !strings.Contains(msg, "cantrip copy") {
					t.Errorf("missing delivery reason or recovery instruction in %q", msg)
				}
			}
			if res := d.HandleCommand("copy"); !res.OK || copied != text {
				t.Errorf("manual copy did not deliver the full result: %+v", res)
			}
		})
	}
}

func TestDeliveryAllowsNextRecordingWhileClipboardRestores(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	if err := os.WriteFile(filepath.Join(dir, "hyprctl"), []byte("#!/bin/sh\nprintf '[]\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	d, done := newRetryTestDaemon(t)
	d.cfg.ASR.Mode = "remote"
	d.cfg.GlowTarget = "monitor"
	d.cfg.PasteMode = "clipboard"
	d.destinationFn = func(context.Context) (platform.Destination, error) { return platform.Destination{}, nil }
	const text = "full dictation"
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) { return asr.Result{Text: text}, nil }
	// The shortcut has been attempted, but the worker cannot report restoration yet.
	restore := make(chan error, 1)
	defer close(restore)
	d.pasteFn = func(string, string, platform.Destination) (<-chan error, error) { return restore, nil }
	notices := make(chan string, 2)
	d.notifyFn = func(_, body string) { notices <- body }
	cues := make(chan string, 8)
	d.cueFn = func(kind string, _ bool) { cues <- kind }

	stopRetryTestDictation(t, d, synthSpeech(8000))
	waitForRetryTestWorker(t, done)
	reader, writer := io.Pipe()
	defer writer.Close()
	defer d.Cancel()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	if res := d.HandleCommand("toggle"); !res.OK || res.Phase != "listening" {
		t.Fatalf("could not start recording before restoration completed: %+v", res)
	}

	restore <- errors.New("could not restore clipboard: wl-copy failed")
	select {
	case notice := <-notices:
		if !strings.Contains(notice, "Clipboard restoration") || strings.Contains(notice, "cantrip copy") {
			t.Errorf("expected a restore-only notice, got %q", notice)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not report failed restoration")
	}
	if status := d.HandleCommand("status").State; status.Phase != "listening" || status.LastError != "" || status.LastText != text {
		t.Errorf("late restoration changed the newer session: %+v", status)
	}
	for len(cues) > 0 {
		if cue := <-cues; cue == "error" {
			t.Error("restoration failure played a delivery error cue")
		}
	}
}
