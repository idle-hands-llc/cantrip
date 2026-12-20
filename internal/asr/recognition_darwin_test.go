package asr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func macRecognitionPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "cantrip-asr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "host.sock")
	t.Setenv("CANTRIP_HOST_SOCK", path)
	return path
}

type macRecognitionRequest struct {
	action string
	wav    []byte
}

func macRecognitionPeer(t *testing.T, responses ...string) <-chan macRecognitionRequest {
	t.Helper()
	listener, err := net.Listen("unix", macRecognitionPath(t))
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan macRecognitionRequest, len(responses))
	finished := make(chan struct{})
	t.Cleanup(func() { _ = listener.Close(); <-finished })
	go func() {
		defer close(finished)
		defer close(requests)
		for _, response := range responses {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				r := bufio.NewReader(conn)
				line, err := platform.ReadLineBounded(r, platform.MaxHostFrameBytes)
				var req map[string]string
				if err != nil || json.Unmarshal(line, &req) != nil {
					t.Errorf("malformed host request: %v", err)
					return
				}
				request := macRecognitionRequest{action: req["action"]}
				if request.action == "asr_transcribe" {
					wavLen, err := strconv.Atoi(req["wav_bytes"])
					if err != nil || wavLen <= 0 || wavLen > 64<<20 {
						t.Errorf("invalid declared WAV length: %q", req["wav_bytes"])
						return
					}
					request.wav = make([]byte, wavLen)
					if _, err := io.ReadFull(r, request.wav); err != nil {
						t.Errorf("reading WAV: %v", err)
						return
					}
				}
				requests <- request
				if response == "" {
					if _, err := r.ReadByte(); !errors.Is(err, io.EOF) {
						t.Errorf("expected host disconnect, got %v", err)
					}
					return
				}
				_, _ = io.WriteString(conn, response+"\n")
			}()
		}
	}()
	return requests
}

func TestMacDefaultLocalRecognitionRoute(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[asr]\nmode = \"local\"\nlocal_endpoint = \""+platform.DefaultLocalASREndpoint+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	wav := audio.EncodeWAV(make([]byte, 320), 16000)
	text := strings.Repeat("transcribed ", 1000) + "end"
	requests := macRecognitionPeer(t, `{"state":"loading"}`, `{"state":"ready"}`, `{"state":"model_error"}`, `{"state":"ready"}`, `{"text":"`+text+`"}`)
	for _, want := range []string{"loading", "ready", "model error"} {
		if got := CheckAllHealth(ctx, cfg, time.Second)["local"]; got.OK != (want == "ready") || got.Detail != want {
			t.Fatalf("host health = %+v, want %q", got, want)
		}
	}
	WarmupConfig(ctx, cfg)
	result, err := TranscribeWithRoute(ctx, wav, cfg)
	if err != nil || result.Kind != "local" || result.Fallback || result.Text != text {
		t.Fatalf("unexpected bundled result: kind=%q text bytes=%d error=%v", result.Kind, len(result.Text), err)
	}
	for _, want := range []string{"asr_health", "asr_health", "asr_health", "asr_health", "asr_transcribe"} {
		got := <-requests
		if got.action != want {
			t.Fatalf("host action = %q, want %q", got.action, want)
		}
		if want == "asr_transcribe" && !bytes.Equal(got.wav, wav) {
			t.Fatal("host received a changed short WAV")
		}
	}
}

func TestMacDefaultWithoutHostNeverUsesTCP(t *testing.T) {
	macRecognitionPath(t) // No listener.
	var hits atomic.Int32
	// Observe any attempted HTTP dial without reserving the user's configured port.
	probe := func(context.Context, string, string) (net.Conn, error) {
		hits.Add(1)
		return nil, errors.New("unexpected HTTP dial")
	}
	oldHealth, oldLocal := sharedTransport, localNoKeepAliveTransport
	sharedTransport = &http.Transport{DialContext: probe}
	localNoKeepAliveTransport = &http.Transport{DialContext: probe}
	t.Cleanup(func() { sharedTransport, localNoKeepAliveTransport = oldHealth, oldLocal })

	cfg := config.Default()
	cfg.ASR.Mode = "local"
	cfg.ASR.LocalEndpoint = "" // Effective default is still the app route.
	ctx := context.Background()
	if h := CheckAllHealth(ctx, cfg, time.Second)["local"]; h.OK || h.Detail != "unavailable" {
		t.Errorf("health without host = %+v", h)
	}
	WarmupConfig(ctx, cfg)
	if _, err := TranscribeWithRoute(ctx, audio.EncodeWAV(make([]byte, 320), 16000), cfg); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Errorf("transcription without host = %v", err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("default local route made %d HTTP dials", got)
	}
}

func TestMacExplicitHTTPRoutesDoNotUseHostRecognition(t *testing.T) {
	macRecognitionPath(t) // No host listener.
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = io.WriteString(w, `{"text":"HTTP fixture"}`)
		}
	}))
	defer server.Close()
	// Use the exact configured URLs without binding their real destination port.
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, server.Listener.Addr().String())
	}
	oldHealth, oldLocal := sharedTransport, localNoKeepAliveTransport
	sharedTransport = &http.Transport{DialContext: dial}
	localNoKeepAliveTransport = &http.Transport{DialContext: dial}
	t.Cleanup(func() {
		sharedTransport.CloseIdleConnections()
		localNoKeepAliveTransport.CloseIdleConnections()
		sharedTransport, localNoKeepAliveTransport = oldHealth, oldLocal
	})

	cfg := config.Default()
	cfg.ASR.LocalEndpoint = platform.DefaultLocalASREndpoint + "?custom=1"
	cfg.ASR.RemoteEndpoint = platform.DefaultLocalASREndpoint
	ctx := context.Background()
	health := CheckAllHealth(ctx, cfg, time.Second)
	for _, mode := range []string{"local", "remote"} {
		if h := health[mode]; h.Bundled || !h.OK {
			t.Errorf("expected HTTP health for %s: %+v", mode, h)
		}
		cfg.ASR.Mode = mode
		if result, err := TranscribeWithRoute(ctx, audio.EncodeWAV(make([]byte, 320), 16000), cfg); result.Text != "HTTP fixture" || err != nil {
			t.Errorf("expected HTTP recognition for %s: %q, %v", mode, result.Text, err)
		}
	}
	if hits.Load() != 4 {
		t.Fatalf("expected two health and two recognition HTTP calls, got %d", hits.Load())
	}
}

func TestMacTranscriptionReportsBundledWAVLimit(t *testing.T) {
	clearCantripEnv(t)
	cfg := config.Default()
	cfg.ASR.Mode = "local"
	assertLimit := func(t *testing.T, wav []byte) {
		t.Helper()
		_, err := TranscribeWithRoute(context.Background(), wav, cfg)
		if err == nil || !strings.Contains(TranscriptionErrorSummary(err), "64 MiB") {
			t.Fatalf("expected transcription error specifying the WAV limit, got %v", err)
		}
	}
	t.Run("malformed input", func(t *testing.T) {
		macRecognitionPath(t) // No listener; header validation precedes host preflight.
		_, err := TranscribeWithRoute(context.Background(), make([]byte, (64<<20)+1), cfg)
		if err == nil || !strings.Contains(TranscriptionErrorSummary(err), "invalid recording WAV") {
			t.Fatalf("expected malformed-WAV error, got %v", err)
		}
	})
	t.Run("native reply", func(t *testing.T) {
		wav := audio.EncodeWAV(make([]byte, 320), 16000)
		macRecognitionPeer(t, `{"state":"invalid_audio"}`)
		assertLimit(t, wav)
	})
}

func TestMacTranscriptionSendsBoundedWAVsInOrder(t *testing.T) {
	cfg := config.Default()
	cfg.ASR.Mode = "local"
	wav := chunkTestWAV(141520, 60)
	requests := macRecognitionPeer(t, `{"text":"First!"}`, `{"text":""}`, `{"text":"Last."}`)
	got, err := TranscribeWithRoute(context.Background(), wav, cfg)
	if err != nil || got.Text != "First! Last." || got.Kind != "local" || got.Fallback {
		t.Fatalf("unexpected bundled result: %+v, %v", got, err)
	}
	var joined []byte
	for req := range requests {
		if dur, ok := audio.RecordedWAVDuration(req.wav); req.action != "asr_transcribe" || !ok || dur > 60 {
			t.Fatalf("unexpected host request: %q, duration %.2f, valid=%t", req.action, dur, ok)
		}
		joined = append(joined, req.wav[44:]...)
	}
	if !bytes.Equal(joined, wav[44:]) {
		t.Fatal("host requests did not reproduce all PCM samples in order")
	}
}

func TestMacRecognitionAutoFailover(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		callerDeadline time.Duration
		cancelCaller   bool
		wantFallback   bool
	}{
		{"model error", `{"state":"unsupported_model"}`, 0, false, true},
		{"attempt timeout", "", 0, false, true},
		{"caller deadline", "", 150 * time.Millisecond, false, false},
		{"caller cancel", "", 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wav := audio.EncodeWAV(make([]byte, 320), 16000)
			requests := macRecognitionPeer(t, tc.response)
			var hits atomic.Int32
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				_, _ = io.WriteString(w, `{"text":"remote backup"}`)
			}))
			defer backup.Close()
			cfg := config.Default()
			cfg.ASR.Mode, cfg.ASR.Prefer = "auto", "local"
			cfg.ASR.RemoteEndpoint = backup.URL
			cfg.HTTPTimeoutSec = 1
			ctx := context.Background()
			wantErr := context.DeadlineExceeded
			if tc.callerDeadline != 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.callerDeadline)
				defer cancel()
			}
			if tc.cancelCaller {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				wantErr = context.Canceled
				go func() { <-requests; cancel() }()
			}
			got, err := TranscribeWithRoute(ctx, wav, cfg)
			if tc.wantFallback {
				if err != nil || !got.Fallback || got.Kind != "remote" || hits.Load() != 1 {
					t.Fatalf("expected configured fallback, result=%+v error=%v hits=%d", got, err, hits.Load())
				}
			} else if !errors.Is(err, wantErr) || hits.Load() != 0 {
				t.Fatalf("expected caller error %v: error=%v hits=%d", wantErr, err, hits.Load())
			}
		})
	}
}
