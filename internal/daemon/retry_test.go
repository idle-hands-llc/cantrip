package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/postprocess"
)

func newRetryTestDaemon(t *testing.T) (*Daemon, <-chan struct{}) {
	t.Helper()
	dir := t.TempDir()
	done := make(chan struct{}, 1)
	cfg := testDaemonConfig(t)
	return &Daemon{
		statePath:        filepath.Join(dir, "state.json"),
		recordingsDir:    filepath.Join(dir, "failed"),
		overlay:          &stubOverlay{},
		cfg:              cfg,
		phase:            "idle",
		startCaptureFn:   unexpectedTestCapture,
		cueFn:            func(string, bool) {},
		onTranscribeDone: func() { done <- struct{}{} },
		pasteFn: func(string, string, platform.Destination) (<-chan error, error) {
			t.Error("unexpected paste")
			return nil, nil
		},
		copyFn: func(context.Context, string) error {
			t.Error("unexpected clipboard copy")
			return nil
		},
	}, done
}

func waitForRetryTestWorker(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for transcription worker")
	}
}

func stopRetryTestDictation(t *testing.T, d *Daemon, pcm []byte) {
	t.Helper()
	d.mu.Lock()
	d.phase = "listening"
	d.recordingAudio = captureAudioSettings(d.cfg)
	d.recordingCleanup = cleanupSettings{d.cfg.PostProcess, d.cfg.Vocabulary}
	d.pcm = pcm
	d.mu.Unlock()
	if res := d.HandleCommand("stop"); !res.OK || res.Phase != "transcribing" {
		t.Fatalf("stop: %+v", res)
	}
}

func writeRetryTestRecording(t *testing.T, d *Daemon, name string, wav []byte) {
	t.Helper()
	if err := os.MkdirAll(d.recordingsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.recordingsDir, name), wav, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readRecordingEntries(t *testing.T, d *Daemon) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(d.recordingsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return entries
}

func TestStopSavesFailedRecording(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	const privateResponse = "private-transcript-sentinel"
	const privateURL = "private-credential-sentinel"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(privateResponse))
	}))
	defer server.Close()
	var sent []byte
	var notice string
	d.cfg.ASR.Mode = "remote"
	d.cfg.ASR.RemoteEndpoint = server.URL + "/transcribe?key=" + privateURL
	d.transcribeRouteFn = func(ctx context.Context, wav []byte, cfg config.Config) (asr.Result, error) {
		sent = wav
		return asr.TranscribeWithRoute(ctx, wav, cfg)
	}
	log := captureTranscriptionLog(t)
	d.notifyFn = func(_, body string) { notice = body }
	stopRetryTestDictation(t, d, synthSpeech(8000))
	waitForRetryTestWorker(t, done)

	entries := readRecordingEntries(t, d)
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".wav") {
		t.Fatalf("want one WAV, got %v", entries)
	}
	path := filepath.Join(d.recordingsDir, entries[0].Name())
	for path, want := range map[string]os.FileMode{d.recordingsDir: 0o700, path: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %o, want %o", path, info.Mode().Perm(), want)
		}
	}
	wav, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(wav, sent) {
		t.Fatalf("saved WAV differs from upload: %v", err)
	}
	status := d.HandleCommand("status")
	if status.Phase != "idle" {
		t.Fatalf("expected idle after failed dictation: %+v", status.State)
	}
	for _, msg := range []string{status.State.LastError, notice, log()} {
		if strings.Contains(msg, privateResponse) || strings.Contains(msg, privateURL) || strings.Contains(msg, server.URL) {
			t.Errorf("ASR error leaked private details: %q", msg)
		}
		if !strings.Contains(msg, "cantrip retry") || !strings.Contains(msg, "HTTP 401") {
			t.Errorf("missing retry guidance or safe ASR status in %q", msg)
		}
	}
}

func TestStopAndRetryKeepWholeRecordingAfterLaterASRRequestFails(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	const rate = 16000
	pcm := synthTone(7152*rate/100, 440)
	whole := audio.EncodeWAV(pcm, rate)
	d.lastText = "previous dictation"
	d.cfg.PostProcess.Enabled = true
	d.transcribeRouteFn = asr.TranscribeWithRoute
	d.notifyFn = func(string, string) {}
	var hits atomic.Int32
	pieces := make(chan []byte, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := hits.Add(1)
		if i > 5 {
			t.Error("unexpected extra request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("read multipart request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("read WAV part: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer f.Close()
		wav, err := io.ReadAll(f)
		maxSeconds := 60.0
		if i > 2 {
			maxSeconds = 30
		}
		if seconds, ok := audio.RecordedWAVDuration(wav); err != nil || !ok || seconds > maxSeconds {
			t.Errorf("request %d: invalid or oversized WAV (%.2f s, cap %.0f s): %v", i, seconds, maxSeconds, err)
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		pieces <- wav[44:]
		switch i {
		case 1:
			_, _ = io.WriteString(w, `{"text":"discard this partial result"}`)
		case 2:
			w.WriteHeader(http.StatusInternalServerError)
		case 3:
			_, _ = io.WriteString(w, `{"text":" First phrase.  "}`)
		case 4:
			_, _ = io.WriteString(w, `{"text":""}`)
		case 5:
			_, _ = io.WriteString(w, `{"text":"Second phrase!"}`)
		}
	}))
	defer server.Close()
	d.cfg.ASR.Mode, d.cfg.ASR.RemoteEndpoint = "remote", server.URL

	var cleaned, copied []string
	d.postprocessFn = func(_ context.Context, text string, _ config.PostProcessConfig, _ []string) (string, error) {
		cleaned = append(cleaned, text)
		return "Cleaned full dictation.", nil
	}
	checkUploads := func(n int) {
		t.Helper()
		var joined []byte
		for range n {
			select {
			case piece := <-pieces:
				joined = append(joined, piece...)
			default:
				t.Fatal("missing recognition request")
			}
		}
		if !bytes.Equal(joined, pcm) {
			t.Fatal("recognition requests did not reproduce the full PCM in order")
		}
	}
	stopRetryTestDictation(t, d, pcm)
	waitForRetryTestWorker(t, done)
	checkUploads(2)
	status := d.HandleCommand("status").State
	if hits.Load() != 2 || len(cleaned) != 0 || status.LastText != "previous dictation" ||
		status.LastASRKind != "" || !strings.Contains(status.LastError, "HTTP 500") {
		t.Fatalf("failure committed a partial result: requests=%d cleanup=%q status=%+v", hits.Load(), cleaned, status)
	}
	entries := readRecordingEntries(t, d)
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".wav") {
		t.Fatalf("expected one pending original: %v", entries)
	}
	path := filepath.Join(d.recordingsDir, entries[0].Name())
	checkOriginal := func(path string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, whole) {
			t.Errorf("retained WAV is not the whole original: %v", err)
		}
	}
	checkOriginal(path)

	// Keep process routing overrides from redirecting retry away from the fake server.
	for _, key := range []string{"CANTRIP_ENDPOINT", "CANTRIP_REMOTE_ENDPOINT", "CANTRIP_ASR_MODE", "CANTRIP_ASR_PREFER"} {
		t.Setenv(key, "")
	}
	// Retry reloads the new cap, but must read the same original and resolve it only after copy.
	d.configPath = filepath.Join(filepath.Dir(d.statePath), "config.toml")
	settings := fmt.Sprintf("[asr]\nmode = 'remote'\nremote_endpoint = '%s'\n[postprocess]\nenabled = true\n", server.URL)
	if err := os.WriteFile(d.configPath, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.UpdateKey(d.configPath, "asr.chunk_seconds", "30"); err != nil {
		t.Fatal(err)
	}
	d.copyFn = func(_ context.Context, text string) error {
		checkOriginal(path)
		copied = append(copied, text)
		return nil
	}
	if res := d.HandleCommand("retry"); !res.OK || res.Phase != "transcribing" || res.DurationSec != 71.52 {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	checkUploads(3)
	status = d.HandleCommand("status").State
	if hits.Load() != 5 || !slices.Equal(cleaned, []string{"First phrase. Second phrase!"}) ||
		!slices.Equal(copied, []string{"Cleaned full dictation."}) || status.LastText != "Cleaned full dictation." ||
		status.LastError != "" || status.LastASRKind != "remote" {
		t.Fatalf("retry did not deliver exactly one full result: requests=%d cleanup=%q copy=%q status=%+v", hits.Load(), cleaned, copied, status)
	}
	if entries := readRecordingEntries(t, d); len(entries) != 1 || entries[0].Name() != filepath.Base(path)+".saved" {
		t.Fatalf("successful retry did not resolve the original: %v", entries)
	}
	checkOriginal(path + ".saved")
}

func TestStopReportsBlankWhenRecordingCannotBeSaved(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	// Make the recording directory path unusable without relying on user privileges.
	const blocker = "not a directory"
	if err := os.WriteFile(d.recordingsDir, []byte(blocker), 0o600); err != nil {
		t.Fatal(err)
	}
	var notice string
	d.notifyFn = func(_, body string) { notice = body }
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{}, nil
	}
	stopRetryTestDictation(t, d, synthSpeech(8000))
	waitForRetryTestWorker(t, done)
	status := d.HandleCommand("status")
	if status.Phase != "idle" {
		t.Fatalf("expected idle after failed dictation: %+v", status.State)
	}
	for _, msg := range []string{status.State.LastError, notice} {
		if msg == "" || strings.Contains(msg, "cantrip retry") {
			t.Errorf("expected an error without retry guidance when no WAV was saved, got %q", msg)
		}
	}
	if got, err := os.ReadFile(d.recordingsDir); err != nil || string(got) != blocker {
		t.Fatalf("unusable recording directory was replaced: %v", err)
	}
}

func TestStopSkipsSilenceWithoutSaving(t *testing.T) {
	d, _ := newRetryTestDaemon(t)
	d.phase = "listening"
	d.recordingAudio = captureAudioSettings(d.cfg)
	d.pcm = make([]byte, 16000)
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		t.Error("silence reached recognition")
		return asr.Result{}, nil
	}
	if res := d.HandleCommand("stop"); !res.OK || res.Skipped != "silence" {
		t.Fatalf("stop: %+v", res)
	}
	if entries := readRecordingEntries(t, d); len(entries) != 0 {
		t.Fatalf("silence saved a recording: %v", entries)
	}
}

func TestStopKeepsFiveNewestRecordingsAcrossOutcomesAndRestarts(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	legacyWAV := audio.EncodeWAV(synthSpeech(8000), 16000)
	writeRetryTestRecording(t, d, "25000101T000000.0-1.wav", legacyWAV)
	writeRetryTestRecording(t, d, "25000101T000000.125-2.wav.saved", legacyWAV)
	backups := []string{
		"000-backup.wav.saved",
		"archive.wav.saved",
		"26000101T000000.0-backup.wav",
		"26009901T000000.0-1.wav",
	}
	backupWAV := audio.EncodeWAV(synthTone(8000, 880), 16000)
	for _, name := range backups {
		writeRetryTestRecording(t, d, name, backupWAV)
	}

	cases := []struct {
		text             string
		asrErr, pasteErr error
		restart          bool
		wantSuffix       string
		retryWinner      bool
		upload           []byte
	}{
		{asrErr: errors.New("server unavailable"), wantSuffix: ".wav"},
		{text: "pasted text", wantSuffix: ".wav.saved"},
		{text: " \t\n", restart: true, wantSuffix: ".wav", retryWinner: true},
		{text: "text with a failed paste", pasteErr: errors.New("destination changed"), wantSuffix: ".wav.saved"},
		{text: "latest text", wantSuffix: ".wav.saved"},
	}
	var retryWAV []byte
	for i := range cases {
		result := &cases[i]
		if result.restart {
			dir := d.recordingsDir
			d, done = newRetryTestDaemon(t)
			d.recordingsDir = dir
		}
		d.transcribeRouteFn = func(_ context.Context, wav []byte, _ config.Config) (asr.Result, error) {
			result.upload = wav
			return asr.Result{Text: result.text}, result.asrErr
		}
		d.pasteFn = func(string, string, platform.Destination) (<-chan error, error) { return nil, result.pasteErr }
		stopRetryTestDictation(t, d, synthTone(8000, float64(440+50*i)))
		waitForRetryTestWorker(t, done)
		if result.retryWinner {
			retryWAV = result.upload
		}
		if result.pasteErr != nil {
			status := d.HandleCommand("status").State
			if status.LastText != result.text || !strings.Contains(status.LastError, "cantrip copy") {
				t.Errorf("paste failure lost manual recovery: %+v", status)
			}
		}
	}

	for _, name := range backups {
		got, err := os.ReadFile(filepath.Join(d.recordingsDir, name))
		if err != nil || !bytes.Equal(got, backupWAV) {
			t.Errorf("unrelated file %q did not retain its bytes: %v", name, err)
		}
	}
	entries := slices.DeleteFunc(readRecordingEntries(t, d), func(entry os.DirEntry) bool {
		return slices.Contains(backups, entry.Name())
	})
	if len(entries) != len(cases) {
		t.Fatalf("want %d retained dictation WAVs, got %v", len(cases), entries)
	}
	for i, entry := range entries {
		if suffix := cases[i].wantSuffix; !strings.HasSuffix(entry.Name(), suffix) {
			t.Errorf("recording %d = %q, want suffix %q", i, entry.Name(), suffix)
		}
		path := filepath.Join(d.recordingsDir, entry.Name())
		wav, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(wav, cases[i].upload) {
			t.Fatalf("retained WAV %d does not match upload: %v", i, err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("recording permissions: %v, %v", info, err)
		}
	}

	d.transcribeRouteFn = func(_ context.Context, wav []byte, _ config.Config) (asr.Result, error) {
		if !bytes.Equal(wav, retryWAV) {
			t.Error("retry did not send the newest unresolved WAV")
		}
		return asr.Result{}, nil
	}
	if res := d.HandleCommand("retry"); !res.OK {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, done)
}

func TestStopKeepsAndRetriesNewestBytesWithLaterRecordingStamps(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	for i := range 5 {
		name := fmt.Sprintf("25000101T00000%d.000000000-%020d.wav", i, i+1)
		writeRetryTestRecording(t, d, name, audio.EncodeWAV(synthTone(8000, float64(440+50*i)), 16000))
	}
	const futureLink = "99990101T000000.0-1.wav.saved"
	links := []string{"20000101T000000.0-1.wav", futureLink}
	target := filepath.Join(t.TempDir(), "archive.wav")
	for _, name := range links {
		if err := os.Symlink(target, filepath.Join(d.recordingsDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	var freshWAV []byte
	d.transcribeRouteFn = func(_ context.Context, wav []byte, _ config.Config) (asr.Result, error) {
		freshWAV = wav
		return asr.Result{}, errors.New("recognizer unavailable")
	}
	stopRetryTestDictation(t, d, synthTone(8000, 880))
	waitForRetryTestWorker(t, done)
	for _, name := range links {
		if got, err := os.Readlink(filepath.Join(d.recordingsDir, name)); err != nil || got != target {
			t.Errorf("recording link %q changed: %q, %v", name, got, err)
		}
	}
	entries := slices.DeleteFunc(readRecordingEntries(t, d), func(entry os.DirEntry) bool {
		return slices.Contains(links, entry.Name())
	})
	if len(entries) != 5 {
		t.Fatalf("want five retained WAVs, got %v", entries)
	}
	if newest := entries[len(entries)-1].Name(); newest >= futureLink {
		t.Errorf("future symlink influenced the newest recording stamp: %q", newest)
	}
	if got, err := os.ReadFile(filepath.Join(d.recordingsDir, entries[4].Name())); err != nil || !bytes.Equal(got, freshWAV) {
		t.Errorf("fresh WAV did not survive as newest: %v", err)
	}
	d.transcribeRouteFn = func(_ context.Context, wav []byte, _ config.Config) (asr.Result, error) {
		if !bytes.Equal(wav, freshWAV) {
			t.Error("retry sent an older recording after a backward clock step")
		}
		return asr.Result{}, nil
	}
	if res := d.HandleCommand("retry"); !res.OK {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, done)
}

func TestStopDeliversRecognizedTextWhenRecordingCannotBeSaved(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	if err := os.WriteFile(d.recordingsDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log := captureTranscriptionLog(t)
	const recognized = "recognized text"
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{Text: recognized}, nil
	}
	var pasted, notice string
	d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { pasted = text; return nil, nil }
	d.notifyFn = func(_, msg string) { notice = msg }
	stopRetryTestDictation(t, d, synthSpeech(8000))
	waitForRetryTestWorker(t, done)
	status := d.HandleCommand("status").State
	if pasted != recognized || status.LastText != recognized {
		t.Errorf("storage error suppressed recognized text: pasted %q, latest %q", pasted, status.LastText)
	}
	for _, msg := range []string{status.LastError, notice} {
		if msg == "" || strings.Contains(msg, "cantrip retry") {
			t.Errorf("expected a storage warning without retry guidance, got %q", msg)
		}
	}
	if output := log(); !strings.Contains(output, d.recordingsDir) {
		t.Errorf("storage failure log does not identify the blocked path: %q", output)
	}
}

func TestDeliveriesCountOnlyTextThatLanded(t *testing.T) {
	for _, test := range []struct {
		name             string
		asrErr, pasteErr error
		want             uint64
	}{
		{name: "pasted", want: 1},
		{name: "not recognized", asrErr: errors.New("server unavailable")},
		{name: "paste failed", pasteErr: errors.New("window changed")},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, done := newRetryTestDaemon(t)
			d.notifyFn = func(string, string) {}
			d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
				return asr.Result{Text: "words", Kind: "local"}, test.asrErr
			}
			d.pasteFn = func(string, string, platform.Destination) (<-chan error, error) { return nil, test.pasteErr }
			stopRetryTestDictation(t, d, synthSpeech(8000))
			waitForRetryTestWorker(t, done)
			if state := d.HandleCommand("status").State; state.Phase != "idle" || state.Deliveries != test.want {
				t.Fatalf("phase %q with %d deliveries, want idle with %d", state.Phase, state.Deliveries, test.want)
			}
		})
	}
}

func TestRetryCopiesNewestProcessedTextAndResolvesItInPlace(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	older := audio.EncodeWAV(synthSpeech(8000), 16000)
	newer := audio.EncodeWAV(synthTone(8000, 880), 16000)
	const olderName = "20261214T162901.123-1.wav"
	const newerName = "20261214T162902.123-2.wav"
	const linkName = "20261214T162903.123-3.wav"
	writeRetryTestRecording(t, d, olderName, older)
	writeRetryTestRecording(t, d, newerName, newer)
	if err := os.Symlink(olderName, filepath.Join(d.recordingsDir, linkName)); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(filepath.Join(d.recordingsDir, newerName))
	if err != nil {
		t.Fatal(err)
	}
	d.configPath = filepath.Join(filepath.Dir(d.statePath), "config.toml")
	d.cfg.PostProcess.Model = "previous-model"
	d.cfg.PostProcess.Endpoint = "https://previous.invalid/cleanup"
	const currentEndpoint = "https://current.invalid/cleanup"
	if err := os.WriteFile(d.configPath, []byte("[asr]\nmode = 'local'\nlocal_endpoint = '"+testLocalASREndpoint+"'\n[postprocess]\nenabled = true\nmodel = 'current-model'\nendpoint = '"+currentEndpoint+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var copied, notice string
	d.transcribeRouteFn = func(_ context.Context, wav []byte, cfg config.Config) (asr.Result, error) {
		if !bytes.Equal(wav, newer) || cfg.EffectiveASRMode() != "local" {
			t.Errorf("retry did not send newest WAV with current routing: mode=%q", cfg.EffectiveASRMode())
		}
		return asr.Result{Text: "raw text", Kind: "local"}, nil
	}
	d.postprocessFn = func(_ context.Context, text string, pp config.PostProcessConfig, _ []string) (string, error) {
		if text != "raw text" || pp.Model != "current-model" || pp.Endpoint != currentEndpoint {
			t.Errorf("cleanup received %q with model %q at %q", text, pp.Model, pp.Endpoint)
		}
		return "Recovered text.", nil
	}
	d.copyFn = func(_ context.Context, text string) error { copied = text; return nil }
	d.notifyFn = func(_, body string) { notice = body }

	if res := d.HandleCommand("retry"); !res.OK || res.Phase != "transcribing" || res.DurationSec != 0.5 {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	if copied != "Recovered text." || notice == "" {
		t.Fatalf("copied %q, notification %q", copied, notice)
	}
	status := d.HandleCommand("status")
	if status.Phase != "idle" || status.State.Deliveries != 1 || status.State.LastText != copied || status.State.LastASRKind != "local" || status.State.PostProcessModel != "current-model" {
		t.Fatalf("unexpected final status: %+v", status.State)
	}
	if entries := readRecordingEntries(t, d); len(entries) != 3 || entries[0].Name() != olderName || entries[1].Name() != newerName+".saved" || entries[2].Name() != linkName {
		t.Fatalf("only the newer WAV should have changed names, got %v", entries)
	}
	if target, err := os.Readlink(filepath.Join(d.recordingsDir, linkName)); err != nil || target != olderName {
		t.Fatalf("retry changed the link: %q, %v", target, err)
	}
	resolved := filepath.Join(d.recordingsDir, newerName+".saved")
	if info, err := os.Stat(resolved); err != nil || !os.SameFile(original, info) || !original.ModTime().Equal(info.ModTime()) {
		t.Fatalf("resolved recording was replaced or renewed: %v, %v", info, err)
	}

	// The following normal dictation uses the same settings just loaded by Retry.
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{Text: "raw text", Kind: "local"}, nil
	}
	var pasted string
	d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { pasted = text; return nil, nil }
	stopRetryTestDictation(t, d, synthSpeech(8000))
	waitForRetryTestWorker(t, done)
	if pasted != copied {
		t.Errorf("normal dictation pasted %q, want %q", pasted, copied)
	}
}

func TestCancelRetryCancelsOnlyCleanupRequest(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	writeRetryTestRecording(t, d, "20261214T162901.123-1.wav", audio.EncodeWAV(synthSpeech(8000), 16000))
	d.lastText = "previous dictation"
	started, canceled := make(chan struct{}, 2), make(chan struct{}, 2)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			canceled <- struct{}{}
		case <-time.After(3 * time.Second):
			t.Error("cleanup request did not cancel")
		}
	}))
	defer srv.Close()
	d.cfg.PostProcess = config.PostProcessConfig{
		Enabled: true, Endpoint: srv.URL, TimeoutSec: 5, Models: []string{"primary", "backup"},
	}
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{Text: "raw text"}, nil
	}
	d.postprocessFn = postprocess.Run
	if res := d.HandleCommand("retry"); !res.OK {
		t.Fatalf("retry: %+v", res)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup request did not start")
	}
	if res := d.HandleCommand("cancel"); !res.Canceled {
		t.Fatalf("cancel: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("cleanup provider did not see cancellation")
	}
	if status := d.HandleCommand("status").State; requests.Load() != 1 || status.LastText != "previous dictation" || status.LastError != "" {
		t.Errorf("cancel changed the result or sent an extra request: requests = %d, status = %+v", requests.Load(), status)
	}
	if entries := readRecordingEntries(t, d); len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".wav") {
		t.Errorf("canceled retry must keep its recording pending: %v", entries)
	}
}

func TestPreviewConfigUpdatesRetryModel(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CANTRIP_HOST_SOCK", filepath.Join(t.TempDir(), "absent.sock"))
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	d.configPath = filepath.Join(filepath.Dir(d.statePath), "config.toml")
	writeRetryTestRecording(t, d, "20261214T162901.123-1.wav", audio.EncodeWAV(synthSpeech(8000), 16000))
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{Text: "raw text"}, nil
	}
	d.postprocessFn = func(_ context.Context, _ string, pp config.PostProcessConfig, _ []string) (string, error) {
		return pp.Model, nil
	}
	var copied string
	d.copyFn = func(_ context.Context, text string) error { copied = text; return nil }

	// Config is accepted both on entry to preview and while preview is running.
	for _, model := range []string{"preview-model", "refreshed-model"} {
		if err := os.WriteFile(d.configPath, []byte("[postprocess]\nenabled = true\nmodel = '"+model+"'\n"+testASRDisabledTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		if res := d.HandleCommand("preview_start"); !res.OK || res.Phase != "preview" {
			t.Fatalf("preview_start: %+v", res)
		}
		if status := d.HandleCommand("status"); status.State.PostProcessModel != model {
			t.Errorf("preview status model = %q, want %q", status.State.PostProcessModel, model)
		}
	}
	if res := d.HandleCommand("preview_stop"); !res.OK || res.Phase != "idle" {
		t.Fatalf("preview_stop: %+v", res)
	}
	if entries := readRecordingEntries(t, d); len(entries) != 1 || entries[0].Name() != "20261214T162901.123-1.wav" {
		t.Fatalf("preview changed the recording pool: %v", entries)
	}
	if res := d.HandleCommand("retry"); !res.OK {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	if copied != "refreshed-model" {
		t.Errorf("retry sent text to %q, want refreshed-model", copied)
	}
}

func TestStopPreservesRecordingCleanupAcrossReload(t *testing.T) {
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CANTRIP_HOST_SOCK", filepath.Join(t.TempDir(), "absent.sock"))
	const raw = "raw dictation"
	for _, tc := range []struct {
		name                  string
		startEnabled          bool
		reloadEnabled         bool
		wantCurrent, wantNext string
	}{
		{"change route", true, true, "start-model", "next-model"},
		{"enable", false, true, raw, "next-model"},
		{"disable", true, false, raw, raw},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, done := newRetryTestDaemon(t)
			d.configPath = filepath.Join(filepath.Dir(d.statePath), "config.toml")
			var writer *io.PipeWriter
			d.startCaptureFn = func(int) (audio.CaptureStream, error) {
				r, w := io.Pipe()
				writer = w
				t.Cleanup(func() { _ = w.Close() })
				return pipeCaptureStream{r}, nil
			}
			d.transcribeRouteFn = func(_ context.Context, _ []byte, cfg config.Config) (asr.Result, error) {
				if cfg.ASR.RemoteModel != "next-whisper" || len(cfg.Vocabulary) != 1 || cfg.Vocabulary[0] != "next-term" {
					t.Errorf("ASR did not use Stop-time model and vocabulary: %q, %v", cfg.ASR.RemoteModel, cfg.Vocabulary)
				}
				return asr.Result{Text: raw}, nil
			}
			var pasted string
			d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { pasted = text; return nil, nil }
			var requests atomic.Int32
			cleanupEndpoint := func(route, otherRoute string) string {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					var req struct{ Model, Instructions, Input string }
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != route+"-model" || r.URL.Path != "/responses" ||
						!strings.Contains(req.Instructions, route+"-term") || strings.Contains(req.Instructions, otherRoute+"-term") || !strings.Contains(req.Input, raw) {
						t.Errorf("unexpected cleanup request to %s at %s: %+v, %v", route, r.URL.Path, req, err)
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"output_text": route + "-model"})
				}))
				t.Cleanup(srv.Close)
				return srv.URL + "/responses"
			}
			startEndpoint, nextEndpoint := cleanupEndpoint("start", "next"), cleanupEndpoint("next", "start")
			defer d.Cancel()
			writeConfig := func(route, endpoint string, enabled bool) {
				t.Helper()
				content := fmt.Sprintf("vocabulary = ['%s-term']\n"+testASRDisabledTOML+"remote_model = '%s-whisper'\n"+
					"[postprocess]\nenabled = %t\nmodel = '%s-model'\nendpoint = '%s'\n", route, route, enabled, route, endpoint)
				if err := os.WriteFile(d.configPath, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			writeConfig("start", startEndpoint, tc.startEnabled)
			var wantRequests int32
			for i, want := range []string{tc.wantCurrent, tc.wantNext} {
				if res := d.Start(); !res.OK || res.Phase != "listening" {
					t.Fatalf("start: %+v", res)
				}
				// The extra sample ensures the capture loop has appended the full chunks.
				if _, err := writer.Write(append(synthSpeech(8192), 0, 0)); err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					writeConfig("next", nextEndpoint, tc.reloadEnabled)
					if res := d.HandleCommand("reload"); !res.OK || res.Phase != "listening" {
						t.Fatalf("reload while listening: %+v", res)
					}
				}
				if res := d.Stop(); !res.OK || res.Phase != "transcribing" {
					t.Fatalf("stop: %+v", res)
				}
				waitForRetryTestWorker(t, done)
				if want != raw {
					wantRequests++
				}
				if got := requests.Load(); pasted != want || got != wantRequests {
					t.Errorf("recording %d: pasted %q with %d total cleanup requests, want %q with %d", i+1, pasted, got, want, wantRequests)
				}
			}
		})
	}
}

func TestCleanupUsesSessionModelAndEndpointAfterReload(t *testing.T) {
	for _, command := range []string{"stop", "retry"} {
		t.Run(command, func(t *testing.T) {
			d, done := newRetryTestDaemon(t)
			d.configPath = filepath.Join(filepath.Dir(d.statePath), "config.toml")
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				var req struct{ Model string }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "session-model" || r.URL.Path != "/session/responses" {
					t.Errorf("cleanup used %q at %q, want session-model at /session/responses: %v", req.Model, r.URL.Path, err)
				}
				_, _ = io.WriteString(w, `{"output_text":"Cleaned text."}`)
			}))
			defer srv.Close()
			writeConfig := func(model, endpoint string) {
				t.Helper()
				raw := "[postprocess]\nenabled = true\nmodels = ['', '" + model + "', 'backup']\nendpoint = '" + srv.URL + endpoint + "'\n" + testASRDisabledTOML
				if err := os.WriteFile(d.configPath, []byte(raw), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			writeConfig("session-model", "/session/responses")
			asrEntered, resumeASR := make(chan struct{}), make(chan struct{})
			d.transcribeRouteFn = func(ctx context.Context, _ []byte, _ config.Config) (asr.Result, error) {
				close(asrEntered)
				select {
				case <-resumeASR:
					return asr.Result{Text: "raw text"}, nil
				case <-ctx.Done():
					return asr.Result{}, ctx.Err()
				}
			}
			var delivered string
			if command == "retry" {
				writeRetryTestRecording(t, d, "20261214T162901.123-1.wav", audio.EncodeWAV(synthSpeech(8000), 16000))
				d.copyFn = func(_ context.Context, text string) error { delivered = text; return nil }
				if res := d.HandleCommand(command); !res.OK {
					t.Fatalf("retry: %+v", res)
				}
			} else {
				if res := d.HandleCommand("reload"); !res.OK || res.State.PostProcessModel != "session-model" {
					t.Fatalf("initial reload: %+v", res)
				}
				d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { delivered = text; return nil, nil }
				stopRetryTestDictation(t, d, synthSpeech(8000))
			}
			t.Cleanup(func() { d.HandleCommand("cancel") })
			select {
			case <-asrEntered:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for ASR")
			}
			writeConfig("new-model", "/new/responses")
			if res := d.HandleCommand("reload"); !res.OK || res.State.PostProcessModel != "new-model" {
				t.Fatalf("reload: %+v", res)
			}
			close(resumeASR)
			waitForRetryTestWorker(t, done)
			if requests.Load() != 1 || delivered != "Cleaned text." {
				t.Errorf("cleanup requests = %d, delivered = %q; want one request and cleaned text", requests.Load(), delivered)
			}
		})
	}
}

func TestStopAndRepeatedBlankRetryKeepRecordingAndLastText(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	d.lastText = "Earlier successful dictation"
	d.cfg.PostProcess.Enabled = true
	d.postprocessFn = func(context.Context, string, config.PostProcessConfig, []string) (string, error) {
		t.Error("unexpected cleanup of blank text")
		return "should not be delivered", nil
	}
	const olderName = "20000101T000000.000-1.wav"
	writeRetryTestRecording(t, d, olderName, audio.EncodeWAV(synthSpeech(8000), 16000))
	var sent []byte
	var notice string
	d.notifyFn = func(_, body string) { notice = body }
	d.transcribeRouteFn = func(_ context.Context, wav []byte, _ config.Config) (asr.Result, error) {
		sent = wav
		return asr.Result{}, nil
	}
	stopRetryTestDictation(t, d, synthTone(8000, 880))
	waitForRetryTestWorker(t, done)
	entries := readRecordingEntries(t, d)
	if len(entries) != 2 || entries[0].Name() != olderName {
		t.Fatalf("want the older WAV and one new WAV, got %v", entries)
	}
	newestName, newWAV := entries[1].Name(), sent
	if status := d.HandleCommand("status"); status.State.LastText != "Earlier successful dictation" || status.State.LastError == "" {
		t.Errorf("blank dictation changed prior text or did not report an error: %+v", status.State)
	}
	if !strings.Contains(notice, "cantrip retry") {
		t.Errorf("missing recovery guidance: %q", notice)
	}

	for _, blank := range []string{"", " \t\u2003\n"} {
		d.transcribeRouteFn = func(_ context.Context, wav []byte, _ config.Config) (asr.Result, error) {
			if !bytes.Equal(wav, newWAV) {
				t.Error("retry changed the recording sent to recognition")
			}
			return asr.Result{Text: blank}, nil
		}
		if res := d.HandleCommand("retry"); !res.OK || res.Phase != "transcribing" {
			t.Fatalf("retry: %+v", res)
		}
		waitForRetryTestWorker(t, done)
		status := d.HandleCommand("status")
		if status.Phase != "idle" || status.State.LastText != "Earlier successful dictation" || status.State.LastError == "" {
			t.Fatalf("blank retry changed prior text, did not report an error, or did not become idle: %+v", status.State)
		}
		for _, msg := range []string{notice, status.State.LastError} {
			if !strings.Contains(msg, d.recordingsDir) {
				t.Errorf("retry guidance omits the location of the retained WAV: %q", msg)
			}
		}
		if entries := readRecordingEntries(t, d); len(entries) != 2 || entries[0].Name() != olderName || entries[1].Name() != newestName {
			t.Fatalf("blank retry changed recording queue: %v", entries)
		}
		if wav, err := os.ReadFile(filepath.Join(d.recordingsDir, newestName)); err != nil || !bytes.Equal(wav, newWAV) {
			t.Fatalf("newest recording changed: %v", err)
		}
	}
}

func TestRetryKeepsRecordingWhenNotDelivered(t *testing.T) {
	for _, test := range []struct {
		name   string
		text   string
		asrErr error
	}{
		{name: "ASR error", asrErr: errors.New("server unavailable")},
		{name: "clipboard timeout", text: "raw text"},
	} {
		t.Run(test.name, func(t *testing.T) {
			d, done := newRetryTestDaemon(t)
			const name = "20261214T162901.123-1.wav"
			wav := audio.EncodeWAV(synthSpeech(8000), 16000)
			writeRetryTestRecording(t, d, name, wav)
			var notice string
			log := captureTranscriptionLog(t)
			d.notifyFn = func(_, body string) { notice = body }
			d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
				return asr.Result{Text: test.text}, test.asrErr
			}
			if test.asrErr == nil {
				d.copyFn = func(ctx context.Context, _ string) error {
					if _, ok := ctx.Deadline(); !ok {
						t.Error("retry copy context has no deadline")
					}
					return context.DeadlineExceeded
				}
			}
			if res := d.HandleCommand("retry"); !res.OK || res.Phase != "transcribing" {
				t.Fatalf("retry: %+v", res)
			}
			waitForRetryTestWorker(t, done)
			status := d.HandleCommand("status")
			if status.Phase != "idle" || status.State.LastText != test.text || status.State.Deliveries != 0 || notice == "" || status.State.LastError == "" {
				t.Fatalf("retry did not return to idle with expected text and an error: notice %q, status %+v", notice, status.State)
			}
			if test.asrErr == nil {
				cause := context.DeadlineExceeded.Error()
				if output := log(); !strings.Contains(output, cause) || strings.Contains(output, test.text) {
					t.Errorf("copy failure should log the cause without the transcript: %q", output)
				}
				if strings.Contains(notice+status.State.LastError, cause) {
					t.Error("copy failure details were not limited to the daemon log")
				}
			}
			if entries := readRecordingEntries(t, d); len(entries) != 1 || entries[0].Name() != name {
				t.Fatalf("expected original recording only, got %v", entries)
			}
			got, err := os.ReadFile(filepath.Join(d.recordingsDir, name))
			if err != nil || !bytes.Equal(got, wav) {
				t.Fatalf("original recording changed: %v", err)
			}
		})
	}
}

func TestRetryReportsRenameFailureAfterCopy(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	const name = "20261214T162901.123-1.wav"
	wav := audio.EncodeWAV(synthSpeech(8000), 16000)
	writeRetryTestRecording(t, d, name, wav)
	path := filepath.Join(d.recordingsDir, name)
	// Do not clobber audio already at the resolved name, even after a successful copy.
	otherWAV := audio.EncodeWAV(synthTone(8000, 880), 16000)
	writeRetryTestRecording(t, d, name+".saved", otherWAV)
	log := captureTranscriptionLog(t)
	var copied, notice string
	d.notifyFn = func(_, body string) { notice = body }
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		return asr.Result{Text: "recovered text"}, nil
	}
	d.copyFn = func(_ context.Context, text string) error { copied = text; return nil }
	if res := d.HandleCommand("retry"); !res.OK {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	status := d.HandleCommand("status").State
	if copied != "recovered text" || status.LastText != copied {
		t.Errorf("rename failure lost recovered text: copied %q, latest %q", copied, status.LastText)
	}
	if status.Deliveries != 1 {
		t.Errorf("%d deliveries after a successful copy, want 1", status.Deliveries)
	}
	if status.LastError == "" || notice == "" {
		t.Errorf("rename failure not reported: status %q, notification %q", status.LastError, notice)
	}
	if output := log(); !strings.Contains(output, path+".saved") {
		t.Errorf("rename failure log does not identify the conflicting path: %q", output)
	}
	for name, want := range map[string][]byte{path: wav, path + ".saved": otherWAV} {
		if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, want) {
			t.Errorf("recording %s changed: %v", name, err)
		}
	}
}

func TestRetryCanBeCanceledAndKeepsRecording(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	const name = "20261214T162901.123-1.wav"
	writeRetryTestRecording(t, d, name, audio.EncodeWAV(synthSpeech(8000), 16000))
	entered := make(chan struct{})
	d.transcribeRouteFn = func(ctx context.Context, _ []byte, _ config.Config) (asr.Result, error) {
		close(entered)
		<-ctx.Done()
		return asr.Result{}, nil // A late blank must not replace cancel with a retry failure.
	}
	t.Cleanup(func() { d.HandleCommand("cancel") })
	if res := d.HandleCommand("retry"); !res.OK || res.Phase != "transcribing" {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, entered)
	if res := d.HandleCommand("retry"); res.OK || res.Phase != "transcribing" || res.Note == "" {
		t.Fatalf("concurrent retry: %+v", res)
	}
	if res := d.HandleCommand("cancel"); !res.OK || !res.Canceled {
		t.Fatalf("cancel: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	if status := d.HandleCommand("status"); status.State.LastError != "" {
		t.Errorf("late result published an error after cancellation: %q", status.State.LastError)
	}
	if entries := readRecordingEntries(t, d); len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("expected original recording only, got %v", entries)
	}
}

func TestRetryRefusesWhileBusyOrWithoutRecordings(t *testing.T) {
	for _, phase := range []string{"idle", "listening", "preview", "pasting"} {
		t.Run(phase, func(t *testing.T) {
			d, _ := newRetryTestDaemon(t)
			d.phase = phase
			wantCount := 0
			if phase != "idle" {
				writeRetryTestRecording(t, d, "20261214T162901.123-1.wav", audio.EncodeWAV(synthSpeech(8000), 16000))
				wantCount = 1
			} else if err := os.Mkdir(d.recordingsDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if res := d.HandleCommand("retry"); res.OK || res.Phase != phase || res.Note == "" {
				t.Fatalf("retry: %+v", res)
			}
			if status := d.HandleCommand("status"); status.Phase != phase {
				t.Fatalf("refused retry changed active phase: %+v", status)
			}
			if entries := readRecordingEntries(t, d); len(entries) != wantCount {
				t.Fatalf("refused retry changed recording list: %v", entries)
			}
		})
	}
}

func TestRetryReportsInvalidNewestWAVWithoutTryingOlderRecording(t *testing.T) {
	d, done := newRetryTestDaemon(t)
	wav := audio.EncodeWAV(synthSpeech(8000), 16000)
	recordings := map[string][]byte{
		"20261214T162901.123-1.wav": wav,
		"20261214T162902.123-2.wav": wav[:100],
	}
	for name, data := range recordings {
		writeRetryTestRecording(t, d, name, data)
	}
	d.transcribeRouteFn = func(context.Context, []byte, config.Config) (asr.Result, error) {
		t.Error("Retry reached ASR despite the invalid newest recording")
		return asr.Result{}, nil
	}
	res := d.HandleCommand("retry")
	if res.OK || res.Phase == "transcribing" {
		waitForRetryTestWorker(t, done)
	}
	if res.OK || res.Phase != "idle" || res.Error == "" {
		t.Errorf("retry: %+v", res)
	}
	if status := d.HandleCommand("status"); status.Phase != "idle" {
		t.Errorf("refused retry changed phase: %+v", status)
	}
	if entries := readRecordingEntries(t, d); len(entries) != len(recordings) {
		t.Errorf("invalid newest recording should leave both WAVs untouched, got %v", entries)
	}
	for name, want := range recordings {
		if got, err := os.ReadFile(filepath.Join(d.recordingsDir, name)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("recording %q was not left intact: %v", name, err)
		}
	}
}

func TestRetryRefusesInvalidConfigAndLeavesRecordingPending(t *testing.T) {
	d, _ := newRetryTestDaemon(t)
	const name = "20261214T162901.123-1.wav"
	writeRetryTestRecording(t, d, name, audio.EncodeWAV(synthSpeech(8000), 16000))
	d.configPath = filepath.Join(filepath.Dir(d.statePath), "config.toml")
	if err := os.WriteFile(d.configPath, []byte("[asr]\nmode = 'invalid'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := d.HandleCommand("retry"); res.OK || res.Phase != "idle" || res.Error == "" {
		t.Fatalf("retry: %+v", res)
	}
	if status := d.HandleCommand("status"); status.Phase != "idle" {
		t.Fatalf("invalid config should leave the daemon idle: %+v", status.State)
	}
	if entries := readRecordingEntries(t, d); len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("invalid config should leave the WAV untouched, got %v", entries)
	}
}
