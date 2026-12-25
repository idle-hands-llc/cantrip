package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/postprocess"
)

func TestDictationsSkipFailingCleanupUntilItRecovers(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	d.cfg.PostProcess = config.PostProcessConfig{Enabled: true, Endpoint: "https://cleanup.invalid", Model: "first"}
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{Text: "raw"}, nil
	}
	down := fmt.Errorf("%w: connection refused", postprocess.ErrUnavailable)
	var up atomic.Bool
	var attempts, checks atomic.Int32
	d.postprocessFn = func(context.Context, string, config.PostProcessConfig, []string) (string, error) {
		attempts.Add(1)
		if !up.Load() {
			return "", down
		}
		return "clean", nil
	}
	d.checkCleanupFn = func(context.Context, config.PostProcessConfig) error {
		if up.Load() {
			checks.Add(1)
			return nil
		}
		if checks.Add(1)%2 == 0 {
			return errors.New("blank output") // Reachable, but still not working.
		}
		return down
	}
	notices := make(chan string, 8)
	d.notifyFn = func(_, body string) { notices <- body }
	var pasted string
	d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { pasted = text; return nil, nil }
	dictate := func(want string, wantAttempts int32) {
		t.Helper()
		stopRetryTestDictation(t, d, synthSpeech(8000))
		waitForRetryTestWorker(t, done)
		if pasted != want || attempts.Load() != wantAttempts {
			t.Fatalf("pasted %q after %d cleanup attempts, want %q after %d", pasted, attempts.Load(), want, wantAttempts)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dictate("raw", 1)
	dictate("raw", 1)
	if state := d.HandleCommand("status").State; !state.PostProcessDegraded || state.LastError == "" {
		t.Fatalf("the outage is not reported: %+v", state)
	}
	if notice := receive(t, notices); !strings.Contains(notice, "unavailable") || len(notices) != 0 {
		t.Fatalf("want one outage notification, got %q and %d more", notice, len(notices))
	}

	// Edited settings get their own attempt.
	d.mu.Lock()
	d.cfg.PostProcess.Model = "second"
	d.mu.Unlock()
	dictate("raw", 2)
	receive(t, notices)

	go d.watchCleanup(ctx, 5*time.Millisecond)
	for deadline := time.Now().Add(3 * time.Second); checks.Load() < 4; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the outage was not checked repeatedly")
		}
	}
	if state := d.HandleCommand("status").State; !state.PostProcessDegraded {
		t.Fatal("a failed check ended the outage")
	}
	up.Store(true)
	if notice := receive(t, notices); !strings.Contains(notice, "working again") {
		t.Fatalf("recovery notified %q", notice)
	}
	if state := d.HandleCommand("status").State; state.PostProcessDegraded || state.LastError != "" {
		t.Fatalf("the outage is still reported: %+v", state)
	}
	after := checks.Load()
	dictate("clean", 3)
	time.Sleep(50 * time.Millisecond)
	if checks.Load() != after {
		t.Fatal("cleanup was checked while it was working")
	}
	if left := len(notices); left != 0 {
		t.Fatalf("%d extra notifications", left)
	}
}

func TestCancelingDuringCleanupIsNotAnOutage(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	d.cfg.PostProcess = config.PostProcessConfig{Enabled: true, Endpoint: "https://cleanup.invalid", Model: "m"}
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{Text: "raw"}, nil
	}
	started := make(chan struct{})
	d.postprocessFn = func(ctx context.Context, _ string, _ config.PostProcessConfig, _ []string) (string, error) {
		close(started)
		<-ctx.Done()
		return "", fmt.Errorf("%w: %w", postprocess.ErrUnavailable, ctx.Err())
	}
	stopRetryTestDictation(t, d, synthSpeech(8000))
	receive(t, started)
	d.Cancel()
	waitForRetryTestWorker(t, done)
	if d.HandleCommand("status").State.PostProcessDegraded {
		t.Fatal("a canceled dictation marked cleanup as failing")
	}
}
