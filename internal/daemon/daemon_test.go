package daemon

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/overlay"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/postprocess"
)

const testLocalASREndpoint = "http://127.0.0.1:0" // No recognizer can listen on port zero.
const testASRDisabledTOML = "\n[asr]\nmode = 'remote'\nlocal_endpoint = '" + testLocalASREndpoint + "'\n"

func testDaemonConfig(t *testing.T) config.Config {
	t.Helper()
	// Match config.Load's environment overrides, including legacy ASR fields.
	for _, name := range []string{
		"CANTRIP_HOTKEY", "CANTRIP_ENDPOINT", "CANTRIP_MODEL", "CANTRIP_LANGUAGE",
		"CANTRIP_GLOW_TARGET", "CANTRIP_GLOW_STYLE", "CANTRIP_PASTE_MODE",
		"CANTRIP_ASR_MODE", "CANTRIP_ASR_PREFER", "CANTRIP_LOCAL_ENDPOINT", "CANTRIP_LOCAL_MODEL",
		"CANTRIP_REMOTE_ENDPOINT", "CANTRIP_REMOTE_MODEL",
	} {
		t.Setenv(name, "")
	}
	cfg := config.Default()
	cfg.ASR.Mode = "remote" // No endpoint, so warmup issues no request.
	cfg.ASR.LocalEndpoint = testLocalASREndpoint
	return cfg
}

func unexpectedTestCapture(int) (audio.CaptureStream, error) {
	return nil, errors.New("no fake capture stream configured for this test")
}

type stubOverlay struct {
	mu     sync.Mutex
	events []overlay.Message
}

func (s *stubOverlay) Send(m overlay.Message) {
	s.mu.Lock()
	s.events = append(s.events, m)
	s.mu.Unlock()
}

func synthSpeech(n int) []byte {
	return synthTone(n, 440)
}

// waitForIdleState waits until the daemon has written its final idle state. Transcription finishes in a
// goroutine that writes the state file after pasting, so a test that returns on the paste alone races that
// write against its TempDir cleanup.
func waitForIdleState(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var snap StateSnapshot
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &snap) == nil && snap.Phase == "idle" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for idle state file")
}

func captureTranscriptionLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daemon.log")
	log, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = log
	t.Cleanup(func() {
		os.Stderr = original
		_ = log.Close()
	})
	return func() string {
		t.Helper()
		out, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
}

func TestStopKillsGlowInstantlyAndRunsPostProcess(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CANTRIP_HOST_SOCK", filepath.Join(t.TempDir(), "absent.sock"))
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	d.cfg.ASR.Mode = "remote" // No ASR endpoint; recognition is faked below.
	d.cfg.PostProcess.Enabled = true
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("unexpected background cleanup request: %s %s", r.Method, r.URL.Path)
		}
		var req struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "first-model" {
			t.Errorf("cleanup request model = %q, want first-model: %v", req.Model, err)
		}
		_, _ = io.WriteString(w, `{"output_text":"Polished text."}`)
	}))
	defer srv.Close()
	d.cfg.PostProcess.Endpoint = srv.URL + "/responses"
	d.cfg.PostProcess.Models = []string{"  ", " first-model ", "backup-model"}

	allowRecognition := make(chan struct{}, 1)
	defer close(allowRecognition)
	d.transcribeRouteFn = func(ctx context.Context, _ []byte, _ config.Config) (asr.Result, error) {
		select {
		case <-allowRecognition:
			return asr.Result{Text: "raw text"}, nil
		case <-ctx.Done():
			return asr.Result{}, ctx.Err()
		}
	}
	var pasted string
	d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { pasted = text; return nil, nil }
	d.postprocessFn = postprocess.Run
	if res := d.Start(); !res.OK {
		t.Fatalf("Start: %+v", res)
	}
	t.Cleanup(func() { d.Cancel() })
	d.mu.Lock()
	d.pcm = synthSpeech(8000)
	d.mu.Unlock()
	if res := d.Stop(); !res.OK || res.Phase != "transcribing" {
		t.Fatalf("Stop: %+v", res)
	}
	ov := d.overlay.(*stubOverlay)
	ov.mu.Lock()
	last := ov.events[len(ov.events)-1]
	ov.mu.Unlock()
	if last.State != "idle" || !last.Instant {
		t.Errorf("expected immediate instant idle event, got %+v", last)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("got %d cleanup requests before recognition completed", got)
	}
	allowRecognition <- struct{}{}
	waitForRetryTestWorker(t, done)
	if got := requests.Load(); got != 1 || pasted != "Polished text." {
		t.Errorf("cleanup requests = %d, pasted = %q; want one request and polished text", got, pasted)
	}
}

type pipeCaptureStream struct{ *io.PipeReader }

func (s pipeCaptureStream) Stop() { _ = s.Close() }

func startStopTailCapture(t *testing.T, rate int, initial []byte) (*Daemon, *io.PipeWriter, <-chan []byte) {
	t.Helper()
	cfg := testDaemonConfig(t)
	cfg.SampleRate = rate
	wavCh := make(chan []byte, 1)
	reader, writer := io.Pipe()
	d := &Daemon{
		recordingsDir:   filepath.Join(t.TempDir(), "failed"),
		overlay:         &stubOverlay{},
		cfg:             cfg,
		phase:           "idle",
		startCaptureFn:  func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil },
		currentTargetFn: func(string) platform.Target { return platform.Target{} },
		transcribeRouteFn: func(_ context.Context, wav []byte, _ config.Config) (asr.Result, error) {
			wavCh <- wav
			return asr.Result{Text: "dictation", Kind: "local"}, nil
		},
		cueFn:   func(string, bool) {},
		pasteFn: func(string, string, platform.Destination) (<-chan error, error) { return nil, nil },
	}
	t.Cleanup(func() {
		d.Cancel()
		_ = writer.Close()
	})
	if res := d.Start(); !res.OK {
		t.Fatalf("Start failed: %+v", res)
	}
	if _, err := writer.Write(initial); err != nil {
		t.Fatal(err)
	}
	return d, writer, wavCh
}

func TestStopKeepsAudioCapturedDuringTail(t *testing.T) {
	initial := append(make([]byte, 1024), synthTone(4096, 440)...) // 32 ms silence + 256 ms voice
	d, writer, wavCh := startStopTailCapture(t, 16000, initial)
	stopDone := make(chan Response, 1)
	go func() { stopDone <- d.Stop() }()
	time.Sleep(100 * time.Millisecond)

	tail := synthTone(512, 1320) // one 32 ms capture chunk
	// An extra sample forces another Read after captureLoop appends the tail.
	// If Stop closed the stream immediately, still check what ASR received.
	if _, err := writer.Write(append(tail, 0, 0)); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if res := <-stopDone; !res.OK || res.Phase != "transcribing" {
		t.Fatalf("unexpected Stop response: %+v", res)
	}
	select {
	case wav := <-wavCh:
		want := audio.EncodeWAV(append(initial, tail...), 16000)
		if !bytes.Equal(wav, want) {
			t.Fatalf("ASR WAV PCM changed or lost the post-Stop chunk: got %d bytes, want %d", len(wav), len(want))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ASR WAV")
	}

	ov := d.overlay.(*stubOverlay)
	ov.mu.Lock()
	defer ov.mu.Unlock()
	var silence, voice bool
	for _, msg := range ov.events {
		if msg.State != "listening" || len(msg.Bands) != 4 || len(msg.Wave) != audio.WaveSamples {
			continue
		}
		hasBands := slices.ContainsFunc(msg.Bands, func(v float64) bool { return v > 0 })
		hasWave := slices.ContainsFunc(msg.Wave, func(v float64) bool { return v != 0 })
		silence = silence || (msg.Level == 0 && !hasBands && !hasWave)
		voice = voice || (msg.Level > 0 && hasBands && hasWave)
	}
	if !silence || !voice {
		t.Errorf("expected overlay frames to distinguish silence from voice: silence=%t, voice=%t", silence, voice)
	}
}

func TestStopKeepsCaptureSampleRateAfterReload(t *testing.T) {
	pcm := synthSpeech(8192)
	d, _, wavCh := startStopTailCapture(t, 16000, pcm)
	cfg := testDaemonConfig(t)
	cfg.SampleRate = 32000
	d.loadConfigFn = func(string) (config.Config, error) { return cfg, nil }
	if res := d.HandleCommand("reload"); !res.OK {
		t.Fatalf("reload: %+v", res)
	}
	if res := d.Stop(); !res.OK || res.Phase != "transcribing" {
		t.Fatalf("Stop: %+v", res)
	}
	select {
	case wav := <-wavCh:
		if rate := binary.LittleEndian.Uint32(wav[24:28]); rate != 16000 {
			t.Fatalf("recorded WAV sample rate = %d, want 16000", rate)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ASR WAV")
	}
}

func TestStopPreservesWAVAndAlignsVisualizationAt22050Hz(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("PATH", dir)
	t.Setenv("CANTRIP_HOST_SOCK", filepath.Join(dir, "absent.sock"))
	const rate, inputBytes = 22050, 215208
	pcm := synthSpeech(inputBytes / 2)
	// Keep the pipe open at Stop: 152 reads of 1,411 bytes retain 243 trim
	// frames (214,326 PCM bytes), while 1,410-byte reads retain only 242.
	const readBytes, wantFrames, wantPCMBytes = 1411, 152, 214326
	d, _, wavCh := startStopTailCapture(t, rate, pcm)
	if res := d.Stop(); !res.OK || res.Phase != "transcribing" {
		t.Fatalf("unexpected Stop response: %+v", res)
	}
	select {
	case wav := <-wavCh:
		want := audio.EncodeWAV(pcm[:wantPCMBytes], rate)
		if !bytes.Equal(wav, want) {
			t.Errorf("ASR WAV differs from original recording: got %d bytes, want %d", len(wav), len(want))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ASR WAV")
	}

	ov := d.overlay.(*stubOverlay)
	ov.mu.Lock()
	defer ov.mu.Unlock()
	analyzer := audio.NewStreamAnalyzer()
	noiseFloor := config.Default().NoiseFloor
	frames, mismatches := 0, 0
	for _, msg := range ov.events {
		if msg.State != "listening" || len(msg.Wave) == 0 {
			continue
		}
		if frames == wantFrames {
			t.Fatal("unexpected extra visualization frame")
		}
		// Round both read boundaries down to include each sample as soon
		// as both of its bytes have arrived.
		start, end := frames*readBytes, (frames+1)*readBytes
		want := analyzer.Analyze(pcm[start&^1:end&^1], rate, noiseFloor)
		if msg.Level != want.Level || !slices.Equal(msg.Bands, want.Bands[:]) || !slices.Equal(msg.Wave, want.Wave[:]) {
			if mismatches == 0 {
				t.Errorf("first visualization mismatch at frame %d (PCM bytes %d:%d)", frames, start&^1, end&^1)
			}
			mismatches++
		}
		frames++
	}
	if frames != wantFrames {
		t.Errorf("got %d visualization frames, want %d", frames, wantFrames)
	}
	if mismatches != 0 {
		t.Errorf("%d of %d visualization frames did not match aligned PCM", mismatches, frames)
	}
}

func TestStopCanceledDuringTail(t *testing.T) {
	d, _, wavCh := startStopTailCapture(t, 16000, synthTone(4608, 440))
	stopDone := make(chan Response, 1)
	go func() { stopDone <- d.Stop() }()
	time.Sleep(50 * time.Millisecond)
	d.Cancel()

	if res := <-stopDone; res.OK {
		t.Fatalf("Stop succeeded after Cancel: %+v", res)
	}
	select {
	case <-wavCh:
		t.Fatal("transcription ran after Cancel during the stop wait")
	default:
	}
}

func TestStopSkipsShortPressDespiteTail(t *testing.T) {
	d, writer, wavCh := startStopTailCapture(t, 16000, synthTone(1536, 440)) // 96 ms
	stopDone := make(chan Response, 1)
	go func() { stopDone <- d.Stop() }()
	time.Sleep(100 * time.Millisecond)

	tail := synthTone(2560, 1320) // 160 ms, bringing the total over the 250 ms minimum
	if _, err := writer.Write(append(tail, 0, 0)); err != nil {
		t.Fatal(err)
	}
	if res := <-stopDone; !res.OK || res.Skipped != "too_short" {
		t.Fatalf("Stop did not skip a short press: %+v", res)
	}
	select {
	case <-wavCh:
		t.Fatal("transcription ran for a short press")
	default:
	}
	if entries := readRecordingEntries(t, d); len(entries) != 0 {
		t.Fatalf("short press saved a recording: %v", entries)
	}
}

func TestStopSkipsAPressWithOnlyAClickAtTheEnd(t *testing.T) {
	// 480 ms of silence, then a 60 ms click. Trimming leaves less than the recognizer accepts.
	d, _, wavCh := startStopTailCapture(t, 16000, append(make([]byte, 15360), synthTone(1920, 440)...))
	if res := d.Stop(); !res.OK || res.Skipped != "too_short" {
		t.Fatalf("Stop did not skip a click: %+v", res)
	}
	select {
	case <-wavCh:
		t.Fatal("a click reached recognition")
	default:
	}
	if entries := readRecordingEntries(t, d); len(entries) != 0 {
		t.Fatalf("a click saved a recording: %v", entries)
	}
}

func TestPostProcessFailsOpenToRawASR(t *testing.T) {
	const privateError = "https://example.invalid?key=private-cleanup-sentinel"
	const privateEndpoint = "https://example.invalid?key=private-failover-sentinel"
	log := captureTranscriptionLog(t)
	dir := t.TempDir()
	ov := &stubOverlay{}
	cfg := testDaemonConfig(t)
	cfg.Sounds = false
	cfg.PostProcess.Enabled = true

	pastedCh := make(chan string, 1)
	var notified []string
	var notifyMu sync.Mutex
	d := &Daemon{
		startCaptureFn:   unexpectedTestCapture,
		statePath:        filepath.Join(dir, "state.json"),
		recordingsDir:    filepath.Join(dir, "failed"),
		overlay:          ov,
		cfg:              cfg,
		phase:            "listening",
		recordingAudio:   captureAudioSettings(cfg),
		recordingCleanup: cleanupSettings{cfg.PostProcess, cfg.Vocabulary},
		style:            "horizon",
		pcm:              synthSpeech(8000),
		cueFn:            func(string, bool) {},
		notifyFn: func(_, body string) {
			notifyMu.Lock()
			notified = append(notified, body)
			notifyMu.Unlock()
		},
		transcribeRouteFn: func(context.Context, []byte, config.Config) (asr.Result, error) {
			return asr.Result{Text: "raw fallback text", Kind: "local", Endpoint: privateEndpoint, Fallback: true}, nil
		},
		postprocessFn: func(context.Context, string, config.PostProcessConfig, []string) (string, error) {
			return "", errors.New(privateError)
		},
		pasteFn: func(text, _ string, _ platform.Destination) (<-chan error, error) {
			pastedCh <- text
			return nil, nil
		},
	}

	_ = d.Stop()
	select {
	case got := <-pastedCh:
		if got != "raw fallback text" {
			t.Fatalf("expected raw ASR fallback, got %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for fail-open paste")
	}
	waitForIdleState(t, d.statePath)

	notifyMu.Lock()
	defer notifyMu.Unlock()
	if len(notified) != 1 {
		t.Fatalf("expected 1 fail-open warning notification, got %v", notified)
	}
	for _, msg := range []string{notified[0], d.HandleCommand("status").State.LastError, log()} {
		if strings.TrimSpace(msg) == "" || strings.Contains(msg, privateError) || strings.Contains(msg, privateEndpoint) {
			t.Errorf("expected safe cleanup warning in %q", msg)
		}
	}
	if entries := readRecordingEntries(t, d); len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".wav.saved") {
		t.Errorf("post-processing failure should retain one resolved recording, got %v", entries)
	}
}

func TestCleanupFailureDeliversWholeRawDictationAndRetry(t *testing.T) {
	const ending = "LAST MARKER: café."
	const privateRefusal = "private-cleanup-refusal"
	raw := strings.Repeat("Synthetic words with the original punctuation.\n", 82) + ending
	type reply struct {
		name, body string
		status     int
	}
	for _, tc := range []struct {
		format  string
		replies []reply
	}{
		{"responses", []reply{
			{"blank", `{"output_text":" "}`, http.StatusOK},
			{"cutoff", `{"status":"incomplete","output_text":"Usable-looking prefix."}`, http.StatusOK},
			{"failed", `{"status":"failed","output_text":"Usable-looking prefix."}`, http.StatusOK},
			{"mixed_refusal", `{"output":[{"type":"message","content":[{"type":"output_text","text":"Usable-looking prefix."},{"type":"refusal","refusal":"` + privateRefusal + `"}]}]}`, http.StatusOK},
			{"shortcut_with_refusal", `{"output_text":"Usable-looking prefix.","output":[{"type":"message","content":[{"type":"refusal","refusal":"` + privateRefusal + `"}]}]}`, http.StatusOK},
		}},
		{"completions", []reply{
			{"blank", `{"choices":[{"message":{"content":" "}}]}`, http.StatusOK},
			{"cutoff", `{"choices":[{"finish_reason":"length","message":{"content":"Usable-looking prefix."}}]}`, http.StatusOK},
			{"content_filter", `{"choices":[{"finish_reason":"content_filter","message":{"content":"Usable-looking prefix."}},{"finish_reason":"stop","message":{"content":"Second choice."}}]}`, http.StatusOK},
			{"mixed_refusal", `{"choices":[{"finish_reason":"stop","message":{"content":"Usable-looking prefix.","refusal":"` + privateRefusal + `"}},{"message":{"content":"Second choice."}}]}`, http.StatusOK},
		}},
		{"messages", []reply{
			{"blank", `{"content":[{"type":"text","text":" "}]}`, http.StatusOK},
			{"cutoff", `{"stop_reason":"max_tokens","content":[{"type":"text","text":"Usable-looking prefix."}]}`, http.StatusOK},
			{"model_context_window_exceeded", `{"stop_reason":"model_context_window_exceeded","content":[{"type":"text","text":"Usable-looking prefix."}]}`, http.StatusOK},
			{"refusal", `{"stop_reason":"refusal","content":[{"type":"text","text":"Usable-looking prefix."}]}`, http.StatusOK},
		}},
	} {
		for _, result := range append(tc.replies, reply{"error", "cleanup-provider-error", http.StatusBadGateway}) {
			t.Run(tc.format+"/"+result.name, func(t *testing.T) {
				d, done := newRetryTestDaemon(t)
				log := captureTranscriptionLog(t)
				var notices []string
				d.notifyFn = func(_, body string) { notices = append(notices, body) }
				var requests atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					var req struct{ Model string }
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "primary" {
						t.Errorf("cleanup model = %q, want primary: %v", req.Model, err)
					}
					w.WriteHeader(result.status)
					_, _ = io.WriteString(w, result.body)
				}))
				defer srv.Close()
				d.cfg.PostProcess = config.PostProcessConfig{
					Enabled: true, Format: tc.format, Endpoint: srv.URL, Model: "legacy", Models: []string{"", "primary", "backup"},
				}
				d.postprocessFn = postprocess.Run
				d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) { return asr.Result{Text: raw}, nil }
				var pasted, copied string
				d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { pasted = text; return nil, nil }
				d.copyFn = func(_ context.Context, text string) error { copied = text; return nil }
				stopRetryTestDictation(t, d, synthSpeech(8000))
				waitForRetryTestWorker(t, done)
				if pasted != raw || requests.Load() != 1 {
					t.Errorf("Stop: got %d requests, full raw paste = %t, ending intact = %t", requests.Load(), pasted == raw, strings.HasSuffix(pasted, ending))
				}

				writeRetryTestRecording(t, d, "20261214T162901.123-1.wav", audio.EncodeWAV(synthSpeech(8000), 16000))
				if res := d.HandleCommand("retry"); !res.OK {
					t.Fatalf("retry: %+v", res)
				}
				waitForRetryTestWorker(t, done)
				wantRequests := int32(2)
				if result.status == http.StatusBadGateway {
					wantRequests = 1 // The service is down, so the retry skips it.
				}
				if copied != raw || requests.Load() != wantRequests {
					t.Errorf("Retry: got %d total requests, full raw copy = %t, ending intact = %t", requests.Load(), copied == raw, strings.HasSuffix(copied, ending))
				}
				status := d.HandleCommand("status").State
				if status.LastText != raw || status.PostProcessModel != "primary" || status.LastError == "" {
					t.Errorf("status full raw = %t, model = %q, warning = %q", status.LastText == raw, status.PostProcessModel, status.LastError)
				}
				for _, message := range append(notices, status.LastError, log()) {
					if strings.Contains(message, privateRefusal) {
						t.Errorf("cleanup warning exposed provider refusal: %q", message)
					}
				}
			})
		}
	}
}

func TestInvalidConfigRefusesStart(t *testing.T) {
	cfg := testDaemonConfig(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	// Valid local mode paired with invalid glow_style must NOT fail open to defaults
	raw := `
glow_style = "not-a-flavor"
[asr]
mode = "local"
local_endpoint = "` + testLocalASREndpoint + `"
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	ov := &stubOverlay{}
	var notified atomic.Int32
	d := &Daemon{
		configPath:      cfgPath,
		statePath:       filepath.Join(dir, "state.json"),
		overlay:         ov,
		cfg:             cfg,
		phase:           "idle",
		style:           "horizon",
		currentTargetFn: func(string) platform.Target { return platform.Target{} },
		cueFn:           func(string, bool) {},
		notifyFn:        func(string, string) { notified.Add(1) },
		startCaptureFn: func(int) (audio.CaptureStream, error) {
			t.Fatal("invalid config reached capture startup")
			return nil, nil
		},
	}

	res := d.Start()
	if res.OK || res.Phase != "idle" || res.Error == "" {
		t.Fatalf("expected Start to refuse invalid config, got %+v", res)
	}
	if notified.Load() != 1 {
		t.Fatalf("expected 1 error notification, got %d", notified.Load())
	}
}

func TestCancelDuringTranscriptionStopsFailoverAndPaste(t *testing.T) {
	dir := t.TempDir()
	primaryEntered := make(chan struct{})
	releasePrimary := make(chan struct{})
	workerDone := make(chan struct{})
	var backupHits atomic.Int32
	var pasteHits atomic.Int32

	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(primaryEntered)
		select {
		case <-releasePrimary:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer primary.Close()

	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "should never paste"})
	}))
	defer backup.Close()

	cfg := testDaemonConfig(t)
	cfg.Sounds = false
	cfg.ASR.Mode = "auto"
	cfg.ASR.Prefer = "remote"
	cfg.ASR.RemoteEndpoint = primary.URL + "/v1/audio/transcriptions"
	cfg.ASR.LocalEndpoint = backup.URL + "/v1/audio/transcriptions"

	d := &Daemon{
		startCaptureFn:    unexpectedTestCapture,
		statePath:         filepath.Join(dir, "state.json"),
		recordingsDir:     filepath.Join(dir, "failed"),
		overlay:           &stubOverlay{},
		cfg:               cfg,
		phase:             "listening",
		recordingAudio:    captureAudioSettings(cfg),
		style:             "horizon",
		pcm:               synthSpeech(8000),
		cueFn:             func(string, bool) {},
		notifyFn:          func(string, string) {},
		onTranscribeDone:  func() { close(workerDone) },
		transcribeRouteFn: asr.TranscribeWithRoute,
		pasteFn:           func(string, string, platform.Destination) (<-chan error, error) { pasteHits.Add(1); return nil, nil },
	}

	res := d.Stop()
	if !res.OK || res.Phase != "transcribing" {
		t.Fatalf("unexpected Stop: %+v", res)
	}

	select {
	case <-primaryEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for primary ASR request")
	}
	cRes := d.Cancel()
	if !cRes.OK || !cRes.Canceled {
		t.Fatalf("unexpected Cancel: %+v", cRes)
	}
	close(releasePrimary)

	select {
	case <-workerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled worker exit")
	}
	if backupHits.Load() != 0 {
		t.Fatalf("expected 0 backup ASR requests after Cancel, got %d", backupHits.Load())
	}
	if pasteHits.Load() != 0 {
		t.Fatalf("expected 0 paste calls after Cancel, got %d", pasteHits.Load())
	}
	if entries := readRecordingEntries(t, d); len(entries) != 0 {
		t.Errorf("canceled dictation should not save a recording, got %v", entries)
	}
	waitForIdleState(t, d.statePath)
}

func TestCancelBeforePasteCommitPreventsPaste(t *testing.T) {
	dir := t.TempDir()
	beforeCommit := make(chan struct{})
	releaseCommit := make(chan struct{})
	workerDone := make(chan struct{})
	var pasteHits atomic.Int32

	cfg := testDaemonConfig(t)
	cfg.Sounds = false
	cfg.PostProcess.Enabled = true

	d := &Daemon{
		startCaptureFn:   unexpectedTestCapture,
		statePath:        filepath.Join(dir, "state.json"),
		recordingsDir:    filepath.Join(dir, "failed"),
		overlay:          &stubOverlay{},
		cfg:              cfg,
		phase:            "listening",
		recordingAudio:   captureAudioSettings(cfg),
		recordingCleanup: cleanupSettings{cfg.PostProcess, cfg.Vocabulary},
		style:            "horizon",
		pcm:              synthSpeech(8000),
		cueFn:            func(string, bool) {},
		notifyFn:         func(string, string) {},
		onTranscribeDone: func() { close(workerDone) },
		transcribeRouteFn: func(context.Context, []byte, config.Config) (asr.Result, error) {
			return asr.Result{Text: "hello", Kind: "local"}, nil
		},
		postprocessFn: func(context.Context, string, config.PostProcessConfig, []string) (string, error) {
			close(beforeCommit)
			<-releaseCommit
			return "Hello.", nil
		},
		pasteFn: func(string, string, platform.Destination) (<-chan error, error) { pasteHits.Add(1); return nil, nil },
	}

	if res := d.Stop(); !res.OK {
		t.Fatalf("Stop failed: %+v", res)
	}
	select {
	case <-beforeCommit:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting to reach pre-commit hook")
	}

	// Cancel completes while worker is paused right before the commit critical section;
	// releasing the worker afterward MUST NOT paste.
	cRes := d.Cancel()
	if !cRes.OK || !cRes.Canceled {
		t.Fatalf("unexpected Cancel: %+v", cRes)
	}
	close(releaseCommit)

	select {
	case <-workerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for worker")
	}
	if pasteHits.Load() != 0 {
		t.Fatalf("old session pasted after Cancel returned: hits=%d", pasteHits.Load())
	}
	if entries := readRecordingEntries(t, d); len(entries) != 0 {
		t.Fatalf("canceled dictation saved a recording: %v", entries)
	}
}

func TestCancelAfterCommitToPasteDoesNotClaimCanceled(t *testing.T) {
	dir := t.TempDir()
	pasteStarted := make(chan struct{})
	releasePaste := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releasePaste) }) }
	t.Cleanup(release)
	workerDone := make(chan struct{})

	cfg := testDaemonConfig(t)
	cfg.Sounds = false
	cfg.PostProcess.Enabled = false

	statePath := filepath.Join(dir, "state.json")
	d := &Daemon{
		startCaptureFn:   unexpectedTestCapture,
		statePath:        statePath,
		recordingsDir:    filepath.Join(dir, "failed"),
		overlay:          &stubOverlay{},
		cfg:              cfg,
		phase:            "listening",
		recordingAudio:   captureAudioSettings(cfg),
		style:            "horizon",
		pcm:              synthSpeech(8000),
		cueFn:            func(string, bool) {},
		notifyFn:         func(string, string) {},
		onTranscribeDone: func() { close(workerDone) },
		transcribeRouteFn: func(context.Context, []byte, config.Config) (asr.Result, error) {
			return asr.Result{Text: "committed words", Kind: "local"}, nil
		},
		pasteFn: func(string, string, platform.Destination) (<-chan error, error) {
			close(pasteStarted)
			<-releasePaste
			return nil, nil
		},
	}

	if res := d.Stop(); !res.OK {
		t.Fatalf("Stop failed: %+v", res)
	}
	select {
	case <-pasteStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for paste to begin")
	}

	// Verify on-disk state.json publishes "pasting" while paste is in flight.
	rawState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state.json while pasting: %v", err)
	}
	var pastingSnap StateSnapshot
	if err := json.Unmarshal(rawState, &pastingSnap); err != nil {
		t.Fatalf("unmarshal state.json while pasting: %v", err)
	}
	if pastingSnap.Phase != "pasting" {
		t.Fatalf("expected on-disk phase \"pasting\" while paste is blocked, got %q", pastingSnap.Phase)
	}

	// Commit already won before paste started: Cancel must NOT report Canceled:true (bounded wait).
	cancelCh := make(chan Response, 1)
	go func() { cancelCh <- d.Cancel() }()
	select {
	case cRes := <-cancelCh:
		if cRes.Canceled || cRes.OK {
			t.Fatalf("expected Cancel after commit-to-paste to report OK=false, Canceled=false; got %+v", cRes)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Cancel deadlocked while paste was blocked")
	}

	// Concurrent Start while pasting must also be rejected cleanly (bounded wait).
	startCh := make(chan Response, 1)
	go func() { startCh <- d.Start() }()
	select {
	case sRes := <-startCh:
		if sRes.OK {
			t.Fatalf("expected Start while pasting to be refused, got %+v", sRes)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start deadlocked while paste was blocked")
	}

	release()
	select {
	case <-workerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for paste worker to finish")
	}
	waitForIdleState(t, d.statePath)
}

func TestStopCueRaceDoesNotOverwriteNewerCancelState(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	cueEntered := make(chan struct{})
	releaseCue := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCue) }) }
	t.Cleanup(release)

	cfg := testDaemonConfig(t)
	cfg.Sounds = true
	d := &Daemon{
		startCaptureFn: unexpectedTestCapture,
		statePath:      statePath,
		overlay:        &stubOverlay{},
		cfg:            cfg,
		phase:          "listening",
		recordingAudio: captureAudioSettings(cfg),
		style:          "horizon",
		pcm:            synthSpeech(8000),
		cueFn: func(kind string, _ bool) {
			if kind == "stop" {
				close(cueEntered)
				<-releaseCue
			}
		},
		notifyFn: func(string, string) {},
		transcribeRouteFn: func(context.Context, []byte, config.Config) (asr.Result, error) {
			return asr.Result{Text: "unused", Kind: "local"}, nil
		},
		pasteFn: func(string, string, platform.Destination) (<-chan error, error) { return nil, nil },
	}

	stopDone := make(chan Response, 1)
	go func() { stopDone <- d.Stop() }()

	select {
	case <-cueEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Stop cue")
	}

	// Cancel completes while Stop is still blocked in its cue (before Stop writes its transcribing snapshot).
	cRes := d.Cancel()
	if !cRes.OK || !cRes.Canceled {
		t.Fatalf("unexpected Cancel during Stop cue: %+v", cRes)
	}
	release()

	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Stop to return")
	}

	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state.json: %v", err)
	}
	var snap StateSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatalf("unmarshal state.json: %v", err)
	}
	if snap.Phase != "idle" {
		t.Fatalf("stale Stop snapshot overwrote newer Cancel state: got phase %q, want \"idle\"", snap.Phase)
	}
}

type failingStream struct {
	err error
}

func (f *failingStream) Read([]byte) (int, error) { return 0, f.err }
func (f *failingStream) Stop()                    {}
func (f *failingStream) Close() error             { return nil }

func TestStartImmediateCaptureEOFEndsInIdleWithErrorState(t *testing.T) {
	dir := t.TempDir()
	ov := &stubOverlay{}
	notifyCh := make(chan string, 1)
	statePath := filepath.Join(dir, "state.json")

	d := &Daemon{
		statePath:       statePath,
		overlay:         ov,
		cfg:             testDaemonConfig(t),
		phase:           "idle",
		style:           "horizon",
		currentTargetFn: func(string) platform.Target { return platform.Target{} },
		startCaptureFn: func(int) (audio.CaptureStream, error) {
			return &failingStream{err: io.EOF}, nil
		},
		cueFn: func(string, bool) {},
		notifyFn: func(_, body string) {
			select {
			case notifyCh <- body:
			default:
			}
		},
	}

	res := d.Start()
	if !res.OK {
		t.Fatalf("Start failed: %+v", res)
	}

	select {
	case <-notifyCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for capture-error notification")
	}

	deadline := time.Now().Add(2 * time.Second)
	var finalSnap StateSnapshot
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(statePath); err == nil && json.Unmarshal(data, &finalSnap) == nil {
			if finalSnap.Phase == "idle" && finalSnap.LastError != "" {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if finalSnap.Phase != "idle" || finalSnap.LastError == "" {
		t.Fatalf("expected final state idle with error after immediate EOF, got %+v", finalSnap)
	}
}

func TestServeForeverRefusesToDisplaceLiveSocketAndPreservesOriginal(t *testing.T) {
	dir, err := os.MkdirTemp("", "mm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	sock := filepath.Join(dir, "m.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen existing: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("alive\n"))
			_ = c.Close()
		}
	}()

	d := &Daemon{
		startCaptureFn: unexpectedTestCapture,
		cfg:            testDaemonConfig(t),
		sockPath:       sock,
		statePath:      filepath.Join(dir, "state.json"),
		overlay:        &stubOverlay{},
	}
	if err := d.ServeForever(); err == nil {
		t.Fatal("expected ServeForever to refuse displacing a live socket")
	}

	// Verify the original listener still accepts and replies with its full marker after rejection.
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatalf("original listener broken after rejected second daemon: %v", err)
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	want := []byte("alive\n")
	buf := make([]byte, len(want))
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != string(want) {
		t.Fatalf("expected original listener marker %q, got %q err=%v", string(want), string(buf), err)
	}
}

type chunkThenBlockStream struct {
	data          []byte
	reads         int
	afterFirstCh  chan struct{}
	afterFirstOnc sync.Once
	stopCh        chan struct{}
	stopOnce      sync.Once
}

func (s *chunkThenBlockStream) Read(p []byte) (int, error) {
	if s.reads == 0 && len(s.data) > 0 {
		s.reads++
		n := copy(p, s.data)
		return n, nil
	}
	if s.afterFirstCh != nil {
		s.afterFirstOnc.Do(func() { close(s.afterFirstCh) })
	}
	<-s.stopCh
	return 0, io.EOF
}

func (s *chunkThenBlockStream) Stop() {
	s.stopOnce.Do(func() { close(s.stopCh) })
}

func (s *chunkThenBlockStream) Close() error {
	s.Stop()
	return nil
}

func synthTone(n int, freqHz float64) []byte {
	pcm := make([]byte, n*2)
	for i := 0; i < n; i++ {
		s := int16(8000 * math.Sin(2*math.Pi*freqHz*float64(i)/16000))
		binary.LittleEndian.PutUint16(pcm[i*2:i*2+2], uint16(s))
	}
	return pcm
}

func TestStopRaceDoesNotSubmitSecondSessionAudio(t *testing.T) {
	testDaemonConfig(t)
	dir := t.TempDir()
	var asrRequests atomic.Int32
	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		asrRequests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "unexpected"})
	}))
	defer asrSrv.Close()

	cfgPath := filepath.Join(dir, "config.toml")
	cfgRaw := "min_seconds = 0.01\nsounds = false\n\n[asr]\nmode = \"local\"\nlocal_endpoint = \"" + asrSrv.URL + "/v1/audio/transcriptions\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfgRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	s1PCM := synthTone(2048, 440)
	s2PCM := synthTone(2048, 1320)

	session1Ready := make(chan struct{})
	session2Ready := make(chan struct{})
	s1 := &chunkThenBlockStream{data: s1PCM, afterFirstCh: session1Ready, stopCh: make(chan struct{})}
	s2 := &chunkThenBlockStream{data: s2PCM, afterFirstCh: session2Ready, stopCh: make(chan struct{})}
	var startCount atomic.Int32

	cueEntered := make(chan struct{})
	releaseCue := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCue) }) }
	t.Cleanup(release)

	d := &Daemon{
		configPath:        cfgPath,
		statePath:         filepath.Join(dir, "state.json"),
		overlay:           &stubOverlay{},
		cfg:               cfg,
		phase:             "idle",
		style:             "horizon",
		transcribeRouteFn: asr.TranscribeWithRoute,
		pasteFn:           func(string, string, platform.Destination) (<-chan error, error) { return nil, nil },
		notifyFn:          func(string, string) {},
		currentTargetFn:   func(string) platform.Target { return platform.Target{} },
		startCaptureFn: func(int) (audio.CaptureStream, error) {
			if startCount.Add(1) == 1 {
				return s1, nil
			}
			return s2, nil
		},
		cueFn: func(kind string, _ bool) {
			if kind == "stop" {
				close(cueEntered)
				<-releaseCue
			}
		},
	}

	if res := d.Start(); !res.OK {
		t.Fatalf("session 1 Start failed: %+v", res)
	}
	select {
	case <-session1Ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session 1 audio chunk")
	}

	stopDone := make(chan Response, 1)
	go func() { stopDone <- d.Stop() }()

	select {
	case <-cueEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Stop cue")
	}

	// Cancel session 1 and start session 2 with distinct audio while Stop is still blocked.
	if cRes := d.Cancel(); !cRes.OK || !cRes.Canceled {
		t.Fatalf("Cancel during Stop failed: %+v", cRes)
	}
	if s2Res := d.Start(); !s2Res.OK {
		t.Fatalf("session 2 Start failed: %+v", s2Res)
	}
	select {
	case <-session2Ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session 2 audio chunk")
	}

	// Release stale Stop; it must never submit session 2's audio.
	release()
	select {
	case stopRes := <-stopDone:
		if !stopRes.Canceled {
			t.Fatalf("expected stale Stop to return Canceled=true, got %+v", stopRes)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stale Stop")
	}

	// Cleanly cancel session 2 before inspecting any ASR uploads.
	_ = d.Cancel()

	if got := asrRequests.Load(); got != 0 {
		t.Fatalf("expected 0 ASR uploads after Cancel, got %d", got)
	}
}
