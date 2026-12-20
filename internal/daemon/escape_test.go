package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

type markerEscapeLease struct {
	path  string
	watch bool
}

func (l markerEscapeLease) Canceled() bool {
	_, err := os.Stat(l.path)
	return l.watch && os.IsNotExist(err)
}

func (l markerEscapeLease) Release() bool { return os.IsNotExist(os.Remove(l.path)) }

func TestDictationEscapeLifecycle(t *testing.T) {
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("PATH", "")
	for _, scenario := range []string{"keypress", "stop collision", "normal stop", "cli cancel", "capture EOF", "capture startup failure", "preview", "shutdown"} {
		t.Run(scenario, func(t *testing.T) {
			reader, writer := io.Pipe()
			t.Cleanup(func() { _ = writer.Close() })
			dir := t.TempDir()
			marker := filepath.Join(dir, "escape-marker")
			cfg := testDaemonConfig(t)
			var armed bool
			tx := make(chan struct{}, 1)
			d := &Daemon{
				statePath:     filepath.Join(dir, "state.json"),
				recordingsDir: filepath.Join(dir, "recordings"),
				overlay:       &stubOverlay{}, cfg: cfg, phase: "idle",
				startCaptureFn: func(int) (audio.CaptureStream, error) {
					if scenario == "capture startup failure" {
						return nil, errors.New("no capture")
					}
					return pipeCaptureStream{reader}, nil
				},
				// The target lookup can outlive Start on capture failure, so stub it
				// rather than relying on the test environment still being in effect.
				currentTargetFn: func(string) platform.Target { return platform.Target{} },
				armEscapeFn: func(_, _ string) dictationEscapeLease {
					armed = true
					if err := os.WriteFile(marker, nil, 0o600); err != nil {
						t.Fatal(err)
					}
					// In the collision case, make Stop (not the watcher) observe the missing marker.
					return markerEscapeLease{marker, scenario != "stop collision"}
				},
				transcribeRouteFn: func(context.Context, []byte, config.Config) (asr.Result, error) {
					if _, err := os.Stat(marker); !os.IsNotExist(err) {
						t.Error("Escape still reachable during transcription")
					}
					tx <- struct{}{}
					return asr.Result{Text: "test dictation"}, nil
				},
				pasteFn: func(string, string, platform.Destination) (<-chan error, error) { return nil, nil },
				cueFn:   func(string, bool) {},
			}
			t.Cleanup(func() { d.Cancel() })
			switch scenario {
			case "preview":
				if res := d.StartPreview(); !res.OK || armed {
					t.Fatalf("preview armed Escape or failed: armed=%v, %+v", armed, res)
				}
				d.StopPreview()
				return
			case "capture startup failure":
				if res := d.Start(); res.OK || armed {
					t.Fatalf("failed capture armed Escape or succeeded: armed=%v, %+v", armed, res)
				}
				return
			}
			if res := d.Start(); !res.OK || !armed {
				t.Fatalf("dictation didn't arm Escape: %+v", res)
			}
			// Ensure a Stop would otherwise have enough speech to transcribe.
			d.mu.Lock()
			d.pcm = synthSpeech(8192)
			done := d.captureDone
			d.mu.Unlock()
			switch scenario {
			case "keypress", "stop collision":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
				if scenario == "stop collision" {
					if res := d.Stop(); !res.Canceled {
						t.Fatalf("Stop did not honor Escape that won unlink: %+v", res)
					}
				}
			case "normal stop":
				if res := d.Stop(); !res.OK || res.Phase != "transcribing" {
					t.Fatalf("unexpected normal Stop response: %+v", res)
				}
				select {
				case <-tx:
				case <-time.After(2 * time.Second):
					t.Fatal("normal Stop did not transcribe")
				}
			case "cli cancel":
				d.Cancel()
			case "capture EOF":
				_ = writer.Close()
			case "shutdown":
				d.finishServing()
				_ = writer.Close()
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("capture did not finish")
			}
			if scenario != "shutdown" {
				waitForIdleState(t, d.statePath)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("unreleased Escape marker: %v", err)
			}
			select {
			case <-tx:
				t.Fatal("unexpected transcription")
			default:
			}
		})
	}
}
