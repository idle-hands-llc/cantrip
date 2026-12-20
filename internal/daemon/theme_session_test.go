package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/overlay"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

func themeTestDaemon(t *testing.T, sender overlay.Sender) *Daemon {
	t.Helper()
	return &Daemon{phase: "idle", cfg: testDaemonConfig(t), overlay: sender,
		startCaptureFn:  unexpectedTestCapture,
		currentTargetFn: func(mode string) platform.Target { return platform.Target{Monitor: mode} },
		cueFn:           func(string, bool) {},
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("fixture timed out")
		var zero T
		return zero
	}
}

type blockedPreviewStop struct {
	*io.PipeReader
	entered chan struct{}
	release chan struct{}
}

func (s blockedPreviewStop) Stop() {
	close(s.entered)
	<-s.release
	_ = s.Close()
}

func TestStartReservesRecordingBeforePreviewCleanup(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	preview, pw := io.Pipe()
	recording, rw := io.Pipe()
	defer pw.Close()
	defer rw.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	opens := 0
	d.startCaptureFn = func(int) (audio.CaptureStream, error) {
		opens++
		if opens == 1 {
			return blockedPreviewStop{preview, entered, release}, nil
		}
		return pipeCaptureStream{recording}, nil
	}
	if res := d.StartPreview(); !res.OK {
		t.Fatalf("start preview: %+v", res)
	}
	started := make(chan Response, 1)
	go func() { started <- d.Start() }()
	receive(t, entered)
	if res := d.StartPreview(); res.OK || res.Phase != "listening" {
		t.Fatalf("competing preview acquired recording reservation: %+v", res)
	}
	if res := d.StopPreview(); !res.OK || res.Phase != "listening" {
		t.Fatalf("late picker stop disturbed recording: %+v", res)
	}
	close(release)
	if res := receive(t, started); !res.OK || res.Phase != "listening" {
		t.Fatalf("recording failed to take over: %+v", res)
	}
	d.Cancel()
}

func TestStartRejectsInvalidConfigDuringLivePreview(t *testing.T) {
	for _, owner := range []string{"picker", "dev"} {
		t.Run(owner, func(t *testing.T) {
			frames := make(chan overlay.Message, 16)
			d := themeTestDaemon(t, frameSender(frames))
			// Even a supported paste override cannot repair a TOML type error.
			t.Setenv("CANTRIP_PASTE_MODE", "clipboard")
			d.overlayProbeFn = func(context.Context) error { return nil }
			d.configPath = filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(d.configPath, []byte(testASRDisabledTOML), 0600); err != nil {
				t.Fatal(err)
			}
			reader, writer := io.Pipe()
			defer writer.Close()
			opens := 0
			d.startCaptureFn = func(int) (audio.CaptureStream, error) {
				opens++
				return pipeCaptureStream{reader}, nil
			}
			var client net.Conn
			var done <-chan struct{}
			var preview Response
			if owner == "dev" {
				client, done, preview = openThemeDevFixture(t, d, ThemeDevRequest{Style: "custom/tone", Roots: d.themeRoots()})
			} else {
				preview = d.StartPreview()
			}
			if !preview.OK || preview.State == nil || preview.State.PreviewMode != "live" {
				t.Fatalf("start live preview: %+v", preview)
			}
			if err := os.WriteFile(d.configPath, []byte("paste_mode = 42\n"+testASRDisabledTOML), 0600); err != nil {
				t.Fatal(err)
			}
			wantPhase := "idle"
			if owner == "dev" {
				wantPhase = "preview"
			}
			if res := d.Start(); res.OK || res.Phase != wantPhase || !strings.Contains(res.Error, "invalid config") || opens != 1 {
				t.Fatalf("rejected start: %+v (capture opened %d times)", res, opens)
			}
			if state := d.HandleCommand("status").State; state.Phase != wantPhase || (owner == "dev" && state.Session != preview.State.Session) {
				t.Fatalf("unexpected state after rejected start: %+v", state)
			}
			written := make(chan error, 1)
			go func() { _, err := writer.Write(synthTone(512, 440)); written <- err }()
			err := receive(t, written)
			if owner == "picker" {
				if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("picker capture not closed: %v", err)
				}
				awaitThemeFrame(t, frames, func(m overlay.Message) bool { return m.State == "idle" && m.Session == preview.State.Session })
			} else {
				if err != nil {
					t.Fatalf("dev capture not retained: %v", err)
				}
				awaitThemeFrame(t, frames, func(m overlay.Message) bool {
					return m.Preview == "dev" && m.Session == preview.State.Session && len(m.Wave) == 32
				})
				_ = client.Close()
				receive(t, done)
			}
		})
	}
}

func openThemeDevFixture(t *testing.T, d *Daemon, req ThemeDevRequest) (net.Conn, <-chan struct{}, Response) {
	t.Helper()
	peer, client := net.Pipe()
	t.Cleanup(func() { client.Close() })
	done := make(chan struct{})
	go func() { defer close(done); d.serveConn(peer) }()
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))
	if err := json.NewEncoder(client).Encode(commandRequest{Command: "theme_dev", Dev: &req}); err != nil {
		t.Fatal(err)
	}
	var res Response
	if err := json.NewDecoder(bufio.NewReader(client)).Decode(&res); err != nil {
		t.Fatal(err)
	}
	_ = client.SetDeadline(time.Time{})
	return client, done, res
}

func TestThemeDevConnectionOwnsSyntheticPreview(t *testing.T) {
	frames := make(chan overlay.Message, 16)
	d := themeTestDaemon(t, frameSender(frames))
	reader, writer := io.Pipe()
	defer writer.Close()
	var captureOpened bool
	d.startCaptureFn = func(int) (audio.CaptureStream, error) {
		captureOpened = true
		return pipeCaptureStream{reader}, nil
	}
	d.overlayProbeFn = func(context.Context) error { return nil }
	req := ThemeDevRequest{Style: "custom/tone", Sim: true, Target: "monitor", Roots: d.themeRoots()}
	client, done, res := openThemeDevFixture(t, d, req)
	if !res.OK || res.State == nil || res.State.PreviewOwner != "dev" || res.State.PreviewMode != "synthetic" {
		t.Fatalf("simulation did not acquire the preview: %+v", res)
	}
	for _, cmd := range []string{"preview_start", "preview_toggle", "preview_stop"} {
		d.HandleCommand(cmd)
		if state := d.HandleCommand("status").State; state.Phase != "preview" || state.Session != res.State.Session {
			t.Fatalf("%s disturbed development preview: %+v", cmd, state)
		}
	}
	if _, _, other := openThemeDevFixture(t, d, req); other.OK {
		t.Fatal("second connection acquired a preview")
	}
	for {
		m := receive(t, frames)
		if len(m.Wave) == audio.WaveSamples {
			if len(m.Bands) != 4 || m.Level <= 0 || m.Monitor != "monitor" || m.Session != res.State.Session {
				t.Fatalf("invalid simulated speech: %+v", m)
			}
			break
		}
	}
	if captureOpened {
		t.Fatal("simulation opened audio capture")
	}
	_ = client.Close()
	receive(t, done)
	if state := d.HandleCommand("status").State; state.Phase != "idle" {
		t.Fatalf("disconnected preview leaked: %+v", state)
	}
	if res := d.StartPreview(); !res.OK || !captureOpened {
		t.Fatalf("ordinary preview did not open live capture: %+v", res)
	}
	if _, _, other := openThemeDevFixture(t, d, req); other.OK {
		t.Fatal("simulation took over a live preview")
	}
	d.StopPreview()
}

type notifyingPreviewStop struct {
	pipeCaptureStream
	stopped chan struct{}
}

func (s notifyingPreviewStop) Stop() {
	s.pipeCaptureStream.Stop()
	close(s.stopped)
}

func TestThemeDevLiveDisconnectReleasesCapture(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	d.overlayProbeFn = func(context.Context) error { return nil }
	reader, writer := io.Pipe()
	defer writer.Close()
	stopped := make(chan struct{})
	var opened bool
	d.startCaptureFn = func(int) (audio.CaptureStream, error) {
		opened = true
		return notifyingPreviewStop{pipeCaptureStream{reader}, stopped}, nil
	}
	client, done, res := openThemeDevFixture(t, d, ThemeDevRequest{Style: "custom/tone", Roots: d.themeRoots()})
	if !res.OK || !opened || res.State.PreviewMode != "live" {
		t.Fatalf("live development preview: opened=%v response=%+v", opened, res)
	}
	_ = client.Close()
	receive(t, done)
	receive(t, stopped)
	closed := make(chan error, 1)
	go func() { _, err := writer.Write([]byte{0, 0}); closed <- err }()
	if err := receive(t, closed); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("live audio was not released on disconnect: %v", err)
	}
}

func TestThemeDevReceivesTerminalEventOnGracefulShutdown(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	d.overlayProbeFn = func(context.Context) error { return nil }
	d.themeStore = themeFixtureStore(t)
	d.prepareThemeFn = func(ctx context.Context, _ string, _ [32]byte) (*themes.Artifact, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	client, handler, res := openThemeDevFixture(t, d, ThemeDevRequest{Style: "custom/tone", Sim: true, Roots: d.themeRoots()})
	if !res.OK {
		t.Fatalf("start development preview: %+v", res)
	}
	d.mu.Lock()
	leaseDone := d.previewOwner.ctx.Done()
	d.mu.Unlock()
	shutdown := make(chan struct{})
	go func() { defer close(shutdown); d.finishServing() }()
	receive(t, leaseDone)
	// The pipe cannot complete the terminal write until the client reads it.
	select {
	case <-shutdown:
		t.Fatal("daemon shut down before delivering the terminal event")
	case <-time.After(50 * time.Millisecond):
	}
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	var terminal ThemeDevEvent
	if err := json.NewDecoder(client).Decode(&terminal); err != nil || !terminal.Terminal || terminal.CaptureError != "" {
		t.Fatalf("graceful shutdown did not end the dev lease successfully: %+v, %v", terminal, err)
	}
	receive(t, shutdown)
	receive(t, handler)
}

func TestRunThemeDevReportsDisconnectWithoutTerminalEvent(t *testing.T) {
	dir, err := os.MkdirTemp("", "mm")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "m.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ack := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			ack <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var request commandRequest
		if err := json.NewDecoder(conn).Decode(&request); err != nil {
			ack <- err
			return
		}
		ack <- json.NewEncoder(conn).Encode(Response{OK: true})
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err = RunThemeDev(ctx, sock, ThemeDevRequest{Style: "custom/tone"}, func(ThemeDevEvent) {})
	if ackErr := receive(t, ack); ackErr != nil {
		t.Fatalf("fixture did not acknowledge the preview: %v", ackErr)
	}
	if !errors.Is(err, io.EOF) {
		t.Fatalf("unexpected disconnect returned %v, want EOF error", err)
	}
}

type frameSender chan overlay.Message

func (s frameSender) Send(m overlay.Message) {
	select {
	case s <- m:
	default:
	}
}

func themeFixtureStore(t *testing.T) themes.Store {
	t.Helper()
	base := t.TempDir()
	store := themes.Store{Sources: filepath.Join(base, "source"), Cache: filepath.Join(base, "cache")}
	if err := os.Mkdir(store.Cache, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteSource("tone", []byte("first")); err != nil {
		t.Fatal(err)
	}
	return store
}

func fixtureArtifact(t *testing.T, store themes.Store, revision int) string {
	t.Helper()
	leaf := fmt.Sprintf("tone.%064x.%s", revision, themes.NativeTarget())
	if err := os.WriteFile(filepath.Join(store.Cache, leaf), []byte("native fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return leaf
}

func awaitThemeFrame(t *testing.T, frames <-chan overlay.Message, pred func(overlay.Message) bool) overlay.Message {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case frame := <-frames:
			if pred(frame) {
				return frame
			}
		case <-deadline:
			t.Fatal("no matching overlay frame")
			return overlay.Message{}
		}
	}
}

func TestStartUsesPreparedThemeWhileRevalidating(t *testing.T) {
	frames := make(chan overlay.Message, 16)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	d.themeCacheIdentity = d.themeStore.CacheIdentity()
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	const id = "custom/tone"
	if err := os.WriteFile(d.configPath, []byte("glow_style = '"+id+"'\n"+testASRDisabledTOML), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	t.Cleanup(d.finishServing)

	leaf := fixtureArtifact(t, d.themeStore, 1)
	entered, release := make(chan struct{}), make(chan struct{})
	var attempts atomic.Int32
	d.prepareThemeFn = func(ctx context.Context, _ string, _ [32]byte) (*themes.Artifact, error) {
		if attempts.Add(1) == 1 {
			return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), leaf)
		}
		close(entered)
		select {
		case <-release:
			return nil, errors.New("invalid fixture shader")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if res := d.HandleCommand("reload"); !res.OK {
		t.Fatalf("prepare while idle: %+v", res)
	}
	if state := awaitIdleThemeStatus(t, d, "prepared"); state.ThemeStyle != id {
		t.Fatalf("wrong theme prepared while idle: %+v", state)
	}

	started := make(chan Response, 1)
	go func() { started <- d.Start() }()
	receive(t, entered)
	if res := receive(t, started); !res.OK || res.Phase != "listening" {
		t.Fatalf("start with blocked revalidation: %+v", res)
	}
	first := receive(t, frames)
	if first.State != "listening" || first.Style != id || first.Shader != leaf {
		t.Fatalf("first listening frame did not use the prepared theme: %+v", first)
	}
	close(release)
	if fallback := receive(t, frames); fallback.State != "listening" || fallback.Session != first.Session || fallback.Style != "horizon" || fallback.Shader != "" {
		t.Fatalf("failed revalidation did not clear the shader: %+v", fallback)
	}
	if state := d.HandleCommand("status").State; state.GlowStyle != id || state.RequestedStyle != "horizon" || !strings.Contains(state.ThemeError, "theme check "+id) {
		t.Fatalf("failed revalidation did not report a theme error without changing config: %+v", state)
	}
}

func awaitIdleThemeStatus(t *testing.T, d *Daemon, want string) *StateSnapshot {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		state := d.HandleCommand("status").State
		if state.Phase == "idle" && state.ThemeStatus == want {
			return state
		}
		if time.Now().After(deadline) {
			t.Fatalf("want theme status %q while idle, got %+v", want, state)
		}
	}
}

func TestStopRevalidatesRetainedThemeWhileIdle(t *testing.T) {
	frames := make(chan overlay.Message, 16)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	d.themeCacheIdentity = d.themeStore.CacheIdentity()
	const id = "custom/tone"
	d.cfg.GlowStyle = id
	cfg := d.cfg
	d.loadConfigFn = func(string) (config.Config, error) { return cfg, nil }
	d.startCaptureFn = func(int) (audio.CaptureStream, error) {
		reader, writer := io.Pipe()
		t.Cleanup(func() { _ = writer.Close() })
		return pipeCaptureStream{reader}, nil
	}
	t.Cleanup(d.finishServing)

	leaf := fixtureArtifact(t, d.themeStore, 1)
	listeningCheck, idleCheck := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	var attempts atomic.Int32
	d.prepareThemeFn = func(ctx context.Context, _ string, _ [32]byte) (*themes.Artifact, error) {
		switch attempts.Add(1) {
		case 1:
			return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), leaf)
		case 2:
			close(listeningCheck)
		case 3:
			close(idleCheck)
			select {
			case <-release:
				return nil, errors.New("invalid fixture shader")
			case <-ctx.Done():
			}
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if res := d.HandleCommand("reload"); !res.OK {
		t.Fatalf("prepare while idle: %+v", res)
	}
	awaitIdleThemeStatus(t, d, "prepared")
	if res := d.Start(); !res.OK {
		t.Fatalf("start: %+v", res)
	}
	receive(t, listeningCheck)
	first := receive(t, frames)
	if first.State != "listening" || first.Style != id || first.Shader != leaf {
		t.Fatalf("did not start with the retained shader: %+v", first)
	}
	if res := d.Stop(); !res.OK || res.Phase != "idle" || res.Skipped != "too_short" {
		t.Fatalf("stop short dictation: %+v", res)
	}
	if terminal := receive(t, frames); terminal.State != "idle" {
		t.Fatalf("missing idle frame: %+v", terminal)
	}
	receive(t, idleCheck)
	close(release)
	if state := awaitIdleThemeStatus(t, d, "error"); state.GlowStyle != id || !strings.Contains(state.ThemeError, "invalid fixture shader") {
		t.Fatalf("idle check did not report the failure without changing config: %+v", state)
	}
	select {
	case frame := <-frames:
		t.Fatalf("idle check sent an unexpected frame: %+v", frame)
	default:
	}
	if res := d.Start(); !res.OK {
		t.Fatalf("start next dictation: %+v", res)
	}
	if next := receive(t, frames); next.State != "listening" || next.Session == first.Session || next.Style != "horizon" || next.Shader != "" {
		t.Fatalf("next dictation did not open with Horizon: %+v", next)
	}
}

func TestRetryRevalidatesRetainedThemeAfterStop(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	d.themeStore = themeFixtureStore(t)
	const id = "custom/tone"
	d.cfg.GlowStyle = id
	cfg := d.cfg
	d.loadConfigFn = func(string) (config.Config, error) { return cfg, nil }
	d.currentTargetFn = func(string) platform.Target { return platform.Target{} }
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{}, errors.New("fixture recognition failed")
	}
	t.Cleanup(d.finishServing)

	leaf := fixtureArtifact(t, d.themeStore, 1)
	listeningCheck, postStopCheck := make(chan struct{}), make(chan struct{})
	releaseReplacement := make(chan struct{})
	var attempts atomic.Int32
	d.prepareThemeFn = func(ctx context.Context, _ string, _ [32]byte) (*themes.Artifact, error) {
		switch attempts.Add(1) {
		case 1:
			return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), leaf)
		case 2:
			close(listeningCheck)
		case 3:
			close(postStopCheck)
		case 4:
			select {
			case <-releaseReplacement:
				return nil, errors.New("invalid fixture shader")
			case <-ctx.Done():
			}
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if res := d.HandleCommand("reload"); !res.OK {
		t.Fatalf("prepare while idle: %+v", res)
	}
	awaitIdleThemeStatus(t, d, "prepared")
	if err := os.WriteFile(filepath.Join(d.themeStore.Sources, "tone.frag"), []byte("broken edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if res := d.Start(); !res.OK || res.Style != id {
		t.Fatalf("start with retained theme: %+v", res)
	}
	receive(t, listeningCheck)
	stopRetryTestDictation(t, d, synthSpeech(8000))
	waitForRetryTestWorker(t, done)
	receive(t, postStopCheck)

	if res := d.Retry(); !res.OK || res.Phase != "transcribing" {
		t.Fatalf("retry with blocked post-stop check: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	close(releaseReplacement)
	if state := awaitIdleThemeStatus(t, d, "error"); state.ThemeStyle != id || !strings.Contains(state.ThemeError, "invalid fixture shader") {
		t.Fatalf("retry did not report the replacement theme check failure: %+v", state)
	}
}

func TestThemeDevLateCompilerCannotOverwriteRecording(t *testing.T) {
	frames := make(chan overlay.Message, 128)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	leaf := fixtureArtifact(t, d.themeStore, 1)
	entered, release := make(chan struct{}), make(chan struct{}, 1)
	defer close(release)
	d.prepareThemeFn = func(_ context.Context, _ string, _ [32]byte) (*themes.Artifact, error) {
		artifact, err := d.themeStore.OpenArtifact(context.Background(), themes.NativeTarget(), leaf)
		close(entered)
		<-release // Deliberately completes despite cancellation.
		return artifact, err
	}
	d.overlayProbeFn = func(context.Context) error { return nil }
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	client, devDone, dev := openThemeDevFixture(t, d, ThemeDevRequest{Style: "custom/tone", Sim: true, Roots: d.themeRoots()})
	if !dev.OK {
		t.Fatalf("dev: %+v", dev)
	}
	receive(t, entered)
	if res := d.Start(); !res.OK {
		t.Fatalf("recording waited on compiler: %+v", res)
	}
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	var terminal ThemeDevEvent
	if err := json.NewDecoder(client).Decode(&terminal); err != nil || !terminal.Terminal || terminal.CaptureError != "" {
		t.Fatalf("takeover did not end the dev lease successfully: %+v, %v", terminal, err)
	}
	receive(t, devDone)
	_ = client.Close() // EOF from an obsolete client.
	_, err := writer.Write(synthTone(512, 440))
	if err != nil {
		t.Fatal(err)
	}
	release <- struct{}{}
	// The obsolete result must release its pin. Wait for that rather than
	// racing a peek at state against the completion goroutine.
	file, err := os.Open(filepath.Join(d.themeStore.Cache, leaf))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("obsolete result retained its artifact")
		}
	}
	state := d.HandleCommand("status").State
	if state.Phase != "listening" || state.RequestedStyle != "horizon" || state.Session == dev.State.Session || state.ThemeError != "" {
		t.Fatalf("late dev result or disconnect changed recording: %+v", state)
	}
	d.Cancel()
	for len(frames) > 0 {
		if frame := <-frames; frame.Shader != "" {
			t.Fatalf("stale artifact requested: %+v", frame)
		}
	}
}

func TestThemeDevRetainsLastGoodAndRecoversAfterSave(t *testing.T) {
	frames := make(chan overlay.Message, 128)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	d.themeCacheIdentity = d.themeStore.CacheIdentity()
	d.cfg.GlowStyle = "custom/tone"
	d.lastError = "dictation failure stays visible"
	oldLeaf, newLeaf := fixtureArtifact(t, d.themeStore, 1), fixtureArtifact(t, d.themeStore, 2)
	var attempts atomic.Int32
	d.prepareThemeFn = func(ctx context.Context, slug string, _ [32]byte) (*themes.Artifact, error) {
		attempts.Add(1)
		source, err := d.themeStore.ReadSource(slug)
		if err != nil {
			return nil, err
		}
		switch string(source) {
		case "first":
			return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), oldLeaf)
		case "fixed":
			return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), newLeaf)
		default:
			return nil, errors.New("invalid fixture shader")
		}
	}
	d.overlayProbeFn = func(context.Context) error { return nil }
	client, done, res := openThemeDevFixture(t, d, ThemeDevRequest{Style: "custom/tone", Sim: true, Roots: d.themeRoots()})
	if !res.OK {
		t.Fatalf("dev: %+v", res)
	}
	dec := json.NewDecoder(client)
	next := func() ThemeDevEvent {
		t.Helper()
		_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
		var event ThemeDevEvent
		if err := dec.Decode(&event); err != nil {
			t.Fatal(err)
		}
		return event
	}
	if event := next(); event.Error != "" {
		t.Fatal(event)
	}
	first := awaitThemeFrame(t, frames, func(frame overlay.Message) bool { return frame.Shader == oldLeaf && len(frame.Wave) == 32 })
	if first.ShaderCache != d.themeCacheIdentity || first.Preview != "dev" {
		t.Fatalf("custom frame is not self-contained: %+v", first)
	}
	source := filepath.Join(d.themeStore.Sources, "tone.frag")
	save := func(value string) {
		t.Helper()
		temp := filepath.Join(d.themeStore.Sources, ".editor-save")
		if err := os.WriteFile(temp, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(temp, source); err != nil {
			t.Fatal(err)
		}
	}
	save("broken")
	if event := next(); !strings.Contains(event.Error, "theme check custom/tone") {
		t.Fatalf("missing diagnostic: %+v", event)
	}
	// Frames already queued when the error arrived may predate the failed save.
	for pending := len(frames); pending > 0; pending-- {
		<-frames
	}
	afterError := awaitThemeFrame(t, frames, func(frame overlay.Message) bool {
		return frame.Session == first.Session && len(frame.Wave) == 32
	})
	if afterError.Shader != oldLeaf || afterError.Style != "custom/tone" {
		t.Fatalf("failed save changed the development preview shader: %+v", afterError)
	}
	time.Sleep(2 * devPollPeriod)
	if got := attempts.Load(); got != 2 {
		t.Fatalf("retried unchanged failed save: %d preparations", got)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if event := next(); !strings.Contains(event.Error, "theme check custom/tone") {
		t.Fatalf("missing deletion diagnostic: %+v", event)
	}
	save("fixed")
	if event := next(); event.Error != "" {
		t.Fatalf("valid save did not recover: %+v", event)
	}
	awaitThemeFrame(t, frames, func(frame overlay.Message) bool { return frame.Shader == newLeaf && len(frame.Wave) == 32 })
	if snap := d.HandleCommand("status").State; snap.LastError != "dictation failure stays visible" || snap.ThemeError != "" {
		t.Fatalf("theme success cleared a dictation error: %+v", snap)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if event := next(); event.Error == "" {
		t.Fatal("deletion did not report error")
	}
	_ = client.Close()
	receive(t, done)
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	if res := d.StartPreview(); !res.OK || res.Style != "horizon" || res.State.GlowStyle != "custom/tone" {
		t.Fatalf("regular preview reused deleted source or changed configuration: %+v", res)
	}
	d.StopPreview()
}

func TestStartDiscardsKnownBrokenThemeFromDevelopmentPreview(t *testing.T) {
	frames := make(chan overlay.Message, 128)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	d.themeCacheIdentity = d.themeStore.CacheIdentity()
	const id = "custom/tone"
	d.cfg.GlowStyle = id
	d.overlayProbeFn = func(context.Context) error { return nil }
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	t.Cleanup(d.finishServing)

	leaf := fixtureArtifact(t, d.themeStore, 1)
	blocked := make(chan struct{})
	var attempts atomic.Int32
	d.prepareThemeFn = func(ctx context.Context, _ string, _ [32]byte) (*themes.Artifact, error) {
		switch attempts.Add(1) {
		case 1:
			return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), leaf)
		case 2:
			return nil, errors.New("invalid fixture shader")
		default:
			close(blocked)
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	client, _, preview := openThemeDevFixture(t, d, ThemeDevRequest{Style: id, Sim: true, Roots: d.themeRoots()})
	if !preview.OK {
		t.Fatalf("start development preview: %+v", preview)
	}
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	dec := json.NewDecoder(client)
	var prepared ThemeDevEvent
	if err := dec.Decode(&prepared); err != nil || prepared.Style != id || prepared.Error != "" || prepared.Terminal {
		t.Fatalf("prepare development theme: %+v, %v", prepared, err)
	}
	awaitThemeFrame(t, frames, func(m overlay.Message) bool { return m.Preview == "dev" && m.Shader == leaf })
	save := filepath.Join(d.themeStore.Sources, ".editor-save")
	if err := os.WriteFile(save, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(save, filepath.Join(d.themeStore.Sources, "tone.frag")); err != nil {
		t.Fatal(err)
	}
	var failed ThemeDevEvent
	if err := dec.Decode(&failed); err != nil || !strings.Contains(failed.Error, "invalid fixture shader") {
		t.Fatalf("broken save was not reported: %+v, %v", failed, err)
	}

	started := make(chan Response, 1)
	go func() { started <- d.Start() }()
	receive(t, blocked)
	if res := receive(t, started); !res.OK || res.Phase != "listening" {
		t.Fatalf("start during development preview: %+v", res)
	}
	first := awaitThemeFrame(t, frames, func(m overlay.Message) bool {
		return m.State == "listening" && m.Session != preview.State.Session
	})
	if first.Style != "horizon" || first.Shader != "" {
		t.Fatalf("dictation reused the known-broken development shader: %+v", first)
	}
}

func TestThemeReloadDoesNotRetargetReplacementPreview(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	d.overlayProbeFn = func(context.Context) error { return nil }
	blocked, release := make(chan struct{}), make(chan struct{})
	allowTarget := sync.OnceFunc(func() { close(release) })
	defer allowTarget()
	d.currentTargetFn = func(mode string) platform.Target {
		if mode == "monitor" {
			close(blocked)
			<-release
		}
		return platform.Target{Monitor: mode}
	}
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(d.configPath, []byte("glow_style = 'scope'\n"+testASRDisabledTOML), 0600); err != nil {
		t.Fatal(err)
	}
	d.lastError = "delivery failure"
	started := make(chan Response, 1)
	go func() { started <- d.StartPreview() }()
	if res := receive(t, started); !res.OK || res.Style != "scope" || res.Target == nil || res.Target.Monitor != "window" {
		t.Fatalf("initial preview did not use fixture config: %+v", res)
	}
	if err := os.WriteFile(d.configPath, []byte("glow_style = 'notch'\nglow_target = 'monitor'\n"+testASRDisabledTOML), 0600); err != nil {
		t.Fatal(err)
	}
	reloaded := make(chan Response, 1)
	go func() { reloaded <- d.HandleCommand("reload") }()
	receive(t, blocked)
	d.StopPreview()
	client, done, res := openThemeDevFixture(t, d, ThemeDevRequest{Style: "custom/tone", Sim: true, Target: "window", Roots: d.themeRoots()})
	if !res.OK {
		t.Fatalf("dev: %+v", res)
	}
	allowTarget()
	if r := receive(t, reloaded); !r.OK {
		t.Fatal(r)
	}
	d.mu.Lock()
	actualTarget := d.target.Monitor
	d.mu.Unlock()
	if actualTarget != "window" {
		t.Fatalf("late reload targeted %q instead of dev override", actualTarget)
	}
	if reload := d.HandleCommand("reload"); reload.State == nil || reload.State.ThemeStyle != "custom/tone" || reload.State.GlowStyle != "notch" || reload.State.LastError != "delivery failure" {
		t.Fatalf("theme reload changed preview ownership or delivery error: %+v", reload.State)
	}
	_ = client.Close()
	receive(t, done)
}

func TestThemeReloadPreparesSaveMadeDuringPendingCompilation(t *testing.T) {
	frames := make(chan overlay.Message, 16)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	d.themeCacheIdentity = d.themeStore.CacheIdentity()
	d.cfg.GlowStyle = "custom/tone"
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(d.configPath, []byte("glow_style = 'custom/tone'\n"+testASRDisabledTOML), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	leaf := fixtureArtifact(t, d.themeStore, 2)
	entered, release := make(chan struct{}), make(chan struct{}, 1)
	defer close(release)
	d.prepareThemeFn = func(ctx context.Context, slug string, _ [32]byte) (*themes.Artifact, error) {
		source, err := d.themeStore.ReadSource(slug)
		if err != nil {
			return nil, err
		}
		if string(source) == "first" {
			close(entered)
			<-release
			return nil, themes.ErrSourceChanged
		}
		return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), leaf)
	}
	if res := d.StartPreview(); !res.OK || res.Style != "horizon" {
		t.Fatalf("start with blocked compilation: %+v", res)
	}
	defer d.StopPreview()
	receive(t, entered)
	if err := os.WriteFile(filepath.Join(d.themeStore.Sources, "tone.frag"), []byte("fixed"), 0600); err != nil {
		t.Fatal(err)
	}
	if res := d.HandleCommand("reload"); !res.OK || res.State.RequestedStyle != "horizon" {
		t.Fatalf("reload with blocked compilation: %+v", res)
	}
	release <- struct{}{}
	awaitThemeFrame(t, frames, func(m overlay.Message) bool { return m.Style == "custom/tone" && m.Shader == leaf })
	if state := d.HandleCommand("status").State; state.ThemeError != "" || state.ThemeStatus != "prepared" {
		t.Fatalf("reload did not activate the new source: %+v", state)
	}
}

func TestThemeReloadRevalidatesPreparationAcrossSourceRevert(t *testing.T) {
	frames := make(chan overlay.Message, 16)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	d.themeCacheIdentity = d.themeStore.CacheIdentity()
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(d.configPath, []byte("glow_style = 'custom/tone'\n"+testASRDisabledTOML), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	leaf := fixtureArtifact(t, d.themeStore, 1)
	save := func(contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d.themeStore.Sources, "tone.frag"), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	afterRevision, afterPrepare := make(chan struct{}), make(chan struct{})
	readSource, complete := make(chan struct{}, 1), make(chan struct{}, 1)
	defer close(readSource)
	defer close(complete)
	var attempts atomic.Int32
	d.prepareThemeFn = func(ctx context.Context, slug string, revision [32]byte) (*themes.Artifact, error) {
		if attempts.Add(1) == 1 {
			// Separate the daemon's check of A from the store's locked read of B.
			close(afterRevision)
			<-readSource
			a, err := d.themeStore.PrepareRevision(ctx, themes.QSB, slug, revision)
			close(afterPrepare)
			<-complete
			return a, err
		}
		return d.themeStore.OpenArtifact(ctx, themes.NativeTarget(), leaf)
	}
	if res := d.StartPreview(); !res.OK || res.Style != "horizon" {
		t.Fatalf("start with blocked preparation: %+v", res)
	}
	defer d.StopPreview()
	receive(t, afterRevision)
	save("#version 450\n") // B: rejected by the v1 assembler even without a compiler.
	readSource <- struct{}{}
	receive(t, afterPrepare)
	save("first") // Restore A before the B result reaches the daemon.
	if res := d.HandleCommand("reload"); !res.OK || res.State.RequestedStyle != "horizon" {
		t.Fatalf("reload with blocked preparation: %+v", res)
	}
	complete <- struct{}{}
	awaitThemeFrame(t, frames, func(m overlay.Message) bool { return m.Style == "custom/tone" && m.Shader == leaf })
	if state := d.HandleCommand("status").State; state.ThemeError != "" || state.ThemeStatus != "prepared" {
		t.Fatalf("obsolete preparation blocked the restored source: %+v", state)
	}
}

func TestReloadKeepsCaptureResponsiveAndPreservesNewRecordingConfig(t *testing.T) {
	frames := make(chan overlay.Message, 32)
	d := themeTestDaemon(t, frameSender(frames))
	dir := t.TempDir()
	d.configPath, d.recordingsDir = filepath.Join(dir, "config.toml"), filepath.Join(dir, "recordings")
	recognizer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer recognizer.Close()
	oldRoute, newRoute := recognizer.URL+"/remote", recognizer.URL+"/local"
	writeConfig := func(mode, route string) {
		t.Helper()
		content := fmt.Sprintf("min_seconds = 0.01\n[asr]\nmode = %q\n%s_endpoint = %q\n", mode, mode, route)
		if err := os.WriteFile(d.configPath, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("remote", oldRoute)
	writers := make(chan *io.PipeWriter, 2)
	d.startCaptureFn = func(int) (audio.CaptureStream, error) {
		reader, writer := io.Pipe()
		t.Cleanup(func() { _ = writer.Close() })
		writers <- writer
		return pipeCaptureStream{reader}, nil
	}
	defer d.Cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var firstLoad sync.Once
	d.loadConfigFn = func(path string) (config.Config, error) {
		fresh, err := config.Load(path)
		firstLoad.Do(func() {
			close(entered)
			<-release
		})
		return fresh, err
	}
	transcribed, done := make(chan config.Config, 1), make(chan struct{})
	d.transcribeRouteFn = func(_ context.Context, _ []byte, cfg config.Config) (asr.Result, error) {
		transcribed <- cfg
		return asr.Result{Text: "fixture dictation"}, nil
	}
	d.pasteFn = func(string, string, platform.Destination) (<-chan error, error) { return nil, nil }
	d.onTranscribeDone = func() { close(done) }
	if res := d.Start(); !res.OK {
		t.Fatalf("start: %+v", res)
	}
	writer := receive(t, writers)
	reloaded := make(chan Response, 1)
	go func() { reloaded <- d.HandleCommand("reload") }()
	receive(t, entered)
	written := make(chan error, 1)
	go func() { _, err := writer.Write(synthTone(1024, 440)); written <- err }()
	awaitThemeFrame(t, frames, func(m overlay.Message) bool { return m.State == "listening" && len(m.Wave) == 32 })
	if err := receive(t, written); err != nil {
		t.Fatal(err)
	}
	canceled := make(chan Response, 1)
	go func() { canceled <- d.Cancel() }()
	if res := receive(t, canceled); !res.OK || !res.Canceled || res.Phase != "idle" {
		t.Fatalf("cancel while config read is blocked: %+v", res)
	}
	writeConfig("local", newRoute)
	started := make(chan Response, 1)
	go func() { started <- d.Start() }()
	if res := receive(t, started); !res.OK {
		t.Fatalf("start a recording with newer config: %+v", res)
	}
	// Use a different endpoint to distinguish the fresh reload from the session's own load.
	reloadedRoute := recognizer.URL + "/reloaded"
	writeConfig("local", reloadedRoute)
	unblock()
	if res := receive(t, reloaded); !res.OK || res.Phase != "listening" {
		t.Fatalf("reload did not recover from one superseding session load: %+v", res)
	}
	writer = receive(t, writers)
	go func() { _, err := writer.Write(append(synthSpeech(1024), 0, 0)); written <- err }()
	if err := receive(t, written); err != nil {
		t.Fatal(err)
	}
	if res := d.Stop(); !res.OK || res.Phase != "transcribing" {
		t.Fatalf("stop replacement recording: %+v", res)
	}
	actual := receive(t, transcribed)
	if endpoint, _ := actual.ResolvedLocalASR(); actual.EffectiveASRMode() != "local" || endpoint != reloadedRoute {
		t.Fatalf("replacement recording used %q mode, local endpoint %q", actual.EffectiveASRMode(), endpoint)
	}
	receive(t, done)
}

func TestReloadReportsSupersededReadErrorWithoutReplacingSessionConfig(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(d.configPath, []byte(testASRDisabledTOML), 0600); err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	defer d.StopPreview()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var firstLoad sync.Once
	d.loadConfigFn = func(path string) (config.Config, error) {
		var first bool
		firstLoad.Do(func() { first = true })
		if first {
			close(entered)
			<-release
			return config.Config{}, errors.New("fixture read failed")
		}
		return config.Load(path)
	}
	reloaded := make(chan Response, 1)
	go func() { reloaded <- d.HandleCommand("reload") }()
	receive(t, entered)
	started := make(chan Response, 1)
	go func() { started <- d.StartPreview() }()
	if res := receive(t, started); !res.OK {
		t.Fatalf("start preview while reload is reading: %+v", res)
	}
	unblock()
	if res := receive(t, reloaded); res.OK || !strings.Contains(res.Error, "fixture read failed") {
		t.Fatalf("superseded reload hid its read error: %+v", res)
	}
	if state := d.HandleCommand("status").State; state.LastError != "" || state.Phase != "preview" {
		t.Fatalf("stale read error affected the preview: %+v", state)
	}
}

func TestThemeReloadKeepsCaptureAndErrorsIndependentOfPreparation(t *testing.T) {
	frames := make(chan overlay.Message, 128)
	d := themeTestDaemon(t, frameSender(frames))
	d.themeStore = themeFixtureStore(t)
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(d.configPath, []byte("glow_style = 'custom/tone'\n"+testASRDisabledTOML), 0600); err != nil {
		t.Fatal(err)
	}
	d.lastError = "recognition failure"
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	entered, release := make(chan struct{}, 4), make(chan struct{}, 1)
	defer close(release)
	d.prepareThemeFn = func(context.Context, string, [32]byte) (*themes.Artifact, error) {
		entered <- struct{}{}
		<-release
		return nil, errors.New("compiler refused fixture shader")
	}
	if res := d.StartPreview(); !res.OK || res.Style != "horizon" {
		t.Fatalf("blocked compiler delayed or hid fallback: %+v", res)
	}
	receive(t, entered)
	if res := d.HandleCommand("reload"); !res.OK || res.State.RequestedStyle != "horizon" || res.State.GlowStyle != "custom/tone" {
		t.Fatalf("reload failed while compiler blocked: %+v", res)
	}
	go func() { _, _ = writer.Write(synthTone(512*2, 440)) }()
	awaitThemeFrame(t, frames, func(frame overlay.Message) bool { return frame.Style == "horizon" && len(frame.Wave) == 32 })
	release <- struct{}{}
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		snap := d.HandleCommand("status").State
		if snap.LastError != "recognition failure" {
			t.Fatalf("lost recognition failure: %+v", snap)
		}
		if snap.ThemeError != "" {
			if !strings.Contains(snap.ThemeError, "theme check custom/tone") || snap.RequestedStyle != "horizon" {
				t.Fatalf("bad theme diagnostic: %+v", snap)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed preparation did not report a theme error")
		}
	}
	select {
	case <-entered:
		t.Fatal("reload duplicated pending preparation")
	default:
	}
	d.StopPreview()
}

type pipeOverlay struct {
	conn    net.Conn
	entered chan struct{}
}

func (o pipeOverlay) Send(msg overlay.Message) {
	select {
	case o.entered <- struct{}{}:
	default:
	}
	_ = json.NewEncoder(o.conn).Encode(msg)
}

func TestStalledOverlayDoesNotBlockCaptureOrStop(t *testing.T) {
	peer, sender := net.Pipe()
	entered := make(chan struct{}, 1)
	queue := overlay.NewQueue(pipeOverlay{sender, entered})
	defer func() { peer.Close(); sender.Close(); queue.Close() }()
	d := themeTestDaemon(t, queue)
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	if res := d.Start(); !res.OK {
		t.Fatalf("start: %+v", res)
	}
	receive(t, entered) // Peer has not read any bytes; the writer is stalled.
	written := make(chan error, 1)
	go func() {
		_, err := writer.Write(synthTone(512*4, 440))
		written <- err
	}()
	if err := receive(t, written); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan Response, 1)
	go func() { stopped <- d.Stop() }()
	if res := receive(t, stopped); !res.OK || res.Skipped != "too_short" {
		t.Fatalf("stop behind stalled peer: %+v", res)
	}
	if res := d.HandleCommand("status"); res.Phase != "idle" {
		t.Fatalf("expected responsive idle state: %+v", res)
	}
	_ = peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	dec := json.NewDecoder(peer)
	var first, last overlay.Message
	if err := dec.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&last); err != nil || first.State != "listening" || last.State != "idle" || !last.Instant || last.Session != first.Session {
		t.Fatalf("missing ordered idle barrier: start=%+v stop=%+v err=%v", first, last, err)
	}
}
