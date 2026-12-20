package asr

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func clearCantripEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"CANTRIP_HOTKEY", "CANTRIP_ENDPOINT", "CANTRIP_MODEL", "CANTRIP_LANGUAGE",
		"CANTRIP_GLOW_TARGET", "CANTRIP_GLOW_STYLE", "CANTRIP_PASTE_MODE",
		"CANTRIP_ASR_MODE", "CANTRIP_ASR_PREFER",
		"CANTRIP_LOCAL_ENDPOINT", "CANTRIP_LOCAL_MODEL",
		"CANTRIP_REMOTE_ENDPOINT", "CANTRIP_REMOTE_MODEL",
	} {
		t.Setenv(k, "")
	}
}

func TestHealthAndTranscribe(t *testing.T) {
	var gotModel, gotFilename string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("MultipartReader: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("NextPart: %v", err)
				return
			}
			b, _ := io.ReadAll(part)
			if part.FormName() == "model" {
				gotModel = string(b)
			}
			if part.FormName() == "file" {
				gotFilename = part.FileName()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "hello from remote"})
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.ASR.Mode = "remote"
	cfg.Endpoint = srv.URL + "/v1/audio/transcriptions"

	h := (Target{Kind: "remote", Endpoint: cfg.Endpoint}).checkHealth(context.Background(), 0)
	if !h.OK {
		t.Fatalf("expected healthy, got %+v", h)
	}

	wav := audio.EncodeWAV(make([]byte, 320), 16000)
	result, err := TranscribeWithRoute(context.Background(), wav, cfg)
	if err != nil || result.Text != "hello from remote" {
		t.Fatalf("transcription = %q: %v", result.Text, err)
	}
	if gotModel != cfg.Model || !strings.HasSuffix(gotFilename, ".wav") {
		t.Fatalf("unexpected multipart fields: model=%q file=%q", gotModel, gotFilename)
	}
}

func TestAutoModeFailsOverBetweenRemoteAndLocal(t *testing.T) {
	failingRemote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("offline"))
	}))
	defer failingRemote.Close()

	healthyLocal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "saved by local parakeet"})
	}))
	defer healthyLocal.Close()

	cfg := config.Default()
	cfg.ASR.Mode = "auto"
	cfg.ASR.Prefer = "remote"
	cfg.ASR.RemoteEndpoint = failingRemote.URL + "/v1/audio/transcriptions"
	cfg.ASR.RemoteModel = "remote-model"
	cfg.ASR.LocalEndpoint = healthyLocal.URL + "/v1/audio/transcriptions"
	cfg.ASR.LocalModel = "local-parakeet"

	wav := audio.EncodeWAV(make([]byte, 320), 16000)
	res, err := TranscribeWithRoute(context.Background(), wav, cfg)
	if err != nil {
		t.Fatalf("expected local fallback to succeed, got %v", err)
	}
	if res.Text != "saved by local parakeet" || res.Kind != "local" || !res.Fallback {
		t.Fatalf("unexpected route result: %+v", res)
	}
}

func TestResolveTargetsRespectsModeAndPrefer(t *testing.T) {
	cfg := config.Default()
	cfg.ASR.LocalEndpoint = "http://127.0.0.1:8786/v1/audio/transcriptions"
	cfg.ASR.RemoteEndpoint = "https://speaches.example/v1/audio/transcriptions"

	cfg.ASR.Mode = "local"
	if got := ResolveTargets(cfg); len(got) != 1 || got[0].Kind != "local" {
		t.Fatalf("local mode: got %+v", got)
	}

	cfg.ASR.Mode = "remote"
	if got := ResolveTargets(cfg); len(got) != 1 || got[0].Kind != "remote" {
		t.Fatalf("remote mode: got %+v", got)
	}

	cfg.ASR.Mode = "auto"
	cfg.ASR.Prefer = "local"
	if got := ResolveTargets(cfg); len(got) != 2 || got[0].Kind != "local" || got[1].Kind != "remote" {
		t.Fatalf("auto prefer=local: got %+v", got)
	}

	cfg.ASR.Prefer = "remote"
	if got := ResolveTargets(cfg); len(got) != 2 || got[0].Kind != "remote" || got[1].Kind != "local" {
		t.Fatalf("auto prefer=remote: got %+v", got)
	}
}

func TestEnsureFileLoadResolveTargetsUsesPlatformDefaultOrder(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := config.EnsureFile(path); err != nil {
		t.Fatalf("EnsureFile: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.ASR.RemoteEndpoint = "https://asr.example/v1/audio/transcriptions"
	targets := ResolveTargets(cfg)
	if len(targets) != 2 {
		t.Fatalf("expected 2 targets in default auto mode, got %+v", targets)
	}
	if wantFirst := platform.DefaultASRPrefer(); targets[0].Kind != wantFirst {
		t.Fatalf("first target = %q, want platform default %q", targets[0].Kind, wantFirst)
	}
}

func TestLocalToRemoteFailoverAndAuthIsolation(t *testing.T) {
	var localAuth, remoteAuth string
	failingLocal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		localAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failingLocal.Close()

	healthyRemote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "from remote backup"})
	}))
	defer healthyRemote.Close()

	cfg := config.Default()
	cfg.ASR.Mode = "auto"
	cfg.ASR.Prefer = "local"
	cfg.ASR.LocalEndpoint = failingLocal.URL + "/v1/audio/transcriptions"
	cfg.ASR.RemoteEndpoint = healthyRemote.URL + "/v1/audio/transcriptions"
	cfg.ASR.RemoteAPIKey = "remote-secret"

	wav := audio.EncodeWAV(make([]byte, 320), 16000)
	res, err := TranscribeWithRoute(context.Background(), wav, cfg)
	if err != nil {
		t.Fatalf("expected remote fallback to succeed: %v", err)
	}
	if res.Text != "from remote backup" || res.Kind != "remote" || !res.Fallback {
		t.Fatalf("unexpected route result: %+v", res)
	}
	if localAuth != "" {
		t.Fatalf("Authorization must never be sent to local target, got %q", localAuth)
	}
	if remoteAuth != "Bearer remote-secret" {
		t.Fatalf("remote Authorization = %q, want Bearer remote-secret", remoteAuth)
	}
}

func TestLegacyKeyDoesNotLeakToNewRemoteEndpoint(t *testing.T) {
	var newProviderAuth, legacyProviderAuth string
	newProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		newProviderAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "ok"})
	}))
	defer newProvider.Close()

	legacyProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyProviderAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "ok"})
	}))
	defer legacyProvider.Close()

	wav := audio.EncodeWAV(make([]byte, 320), 16000)

	// Case 1: asr.remote_endpoint points to a new provider -> legacy api_key must NOT be sent
	cfg := config.Default()
	cfg.ASR.Mode = "remote"
	cfg.Endpoint = legacyProvider.URL + "/v1/audio/transcriptions"
	cfg.APIKey = "legacy-secret"
	cfg.ASR.RemoteEndpoint = newProvider.URL + "/v1/audio/transcriptions"
	if _, err := TranscribeWithRoute(context.Background(), wav, cfg); err != nil {
		t.Fatalf("new provider call failed: %v", err)
	}
	if newProviderAuth != "" {
		t.Fatalf("legacy api_key leaked to new remote_endpoint: %q", newProviderAuth)
	}

	// Case 2: asr.remote_endpoint unset -> inherits legacy endpoint and legacy api_key
	cfg.ASR.RemoteEndpoint = ""
	if _, err := TranscribeWithRoute(context.Background(), wav, cfg); err != nil {
		t.Fatalf("legacy provider call failed: %v", err)
	}
	if legacyProviderAuth != "Bearer legacy-secret" {
		t.Fatalf("legacy provider Authorization = %q, want Bearer legacy-secret", legacyProviderAuth)
	}
}

func TestMalformed200ResponseFailsOver(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"html_proxy_page", "<html><body>502 Bad Gateway</body></html>"},
		{"missing_text_field", `{"status":"ok"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			badPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer badPrimary.Close()

			goodBackup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]string{"text": "clean fallback"})
			}))
			defer goodBackup.Close()

			cfg := config.Default()
			cfg.ASR.Mode = "auto"
			cfg.ASR.Prefer = "remote"
			cfg.ASR.RemoteEndpoint = badPrimary.URL + "/v1/audio/transcriptions"
			cfg.ASR.LocalEndpoint = goodBackup.URL + "/v1/audio/transcriptions"

			wav := audio.EncodeWAV(make([]byte, 320), 16000)
			res, err := TranscribeWithRoute(context.Background(), wav, cfg)
			if err != nil {
				t.Fatalf("expected failover on %s, got %v", tc.name, err)
			}
			if res.Text != "clean fallback" || !res.Fallback {
				t.Fatalf("unexpected result: %+v", res)
			}
		})
	}
}

func TestBlankTextDoesNotTriggerFailover(t *testing.T) {
	var backupHits atomic.Int32
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "should not run"})
	}))
	defer backup.Close()

	for _, blank := range []string{"", " \t\u2003\n"} {
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]string{"text": blank})
		}))
		cfg := config.Default()
		cfg.ASR.Mode = "auto"
		cfg.ASR.Prefer = "remote"
		cfg.ASR.RemoteEndpoint = primary.URL + "/v1/audio/transcriptions"
		cfg.ASR.LocalEndpoint = backup.URL + "/v1/audio/transcriptions"
		res, err := TranscribeWithRoute(context.Background(), audio.EncodeWAV(make([]byte, 320), 16000), cfg)
		primary.Close()
		if err != nil || res.Text != "" || res.Fallback || backupHits.Load() != 0 {
			t.Fatalf("blank text should succeed without failover: res=%+v err=%v hits=%d", res, err, backupHits.Load())
		}
	}
}

func TestCanceledContextStopsFailover(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var backupHits atomic.Int32
	primaryEntered := make(chan struct{})
	releasePrimary := make(chan struct{})

	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(primaryEntered)
		select {
		case <-releasePrimary:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer func() {
		close(releasePrimary)
		primary.Close()
	}()

	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "unexpected"})
	}))
	defer backup.Close()

	cfg := config.Default()
	cfg.ASR.Mode = "auto"
	cfg.ASR.Prefer = "remote"
	cfg.ASR.RemoteEndpoint = primary.URL + "/v1/audio/transcriptions"
	cfg.ASR.LocalEndpoint = backup.URL + "/v1/audio/transcriptions"

	done := make(chan error, 1)
	go func() {
		_, err := TranscribeWithRoute(ctx, audio.EncodeWAV(make([]byte, 320), 16000), cfg)
		done <- err
	}()

	select {
	case <-primaryEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for primary request")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected cancellation error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled TranscribeWithRoute")
	}
	if backupHits.Load() != 0 {
		t.Fatalf("backup received %d requests after cancel, want 0", backupHits.Load())
	}
}

func authorizationCapture(t *testing.T, text string) (string, <-chan string) {
	t.Helper()
	clearCantripEnv(t)
	auth := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case auth <- r.Header.Get("Authorization"):
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": text})
	}))
	t.Cleanup(server.Close)
	return server.URL + "/v1/audio/transcriptions", auth
}

func assertTranscriptionAuthorization(t *testing.T, raw string, auth <-chan string, wantText, wantAuth string) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	res, err := TranscribeWithRoute(context.Background(), audio.EncodeWAV(make([]byte, 320), 16000), cfg)
	if err != nil || res.Text != wantText {
		t.Fatalf("transcription = %q, want %q: %v", res.Text, wantText, err)
	}
	select {
	case got := <-auth:
		if got != wantAuth {
			t.Fatalf("Authorization = %q, want %q", got, wantAuth)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Authorization header")
	}
}

func TestLegacyEnvOverrideDoesNotForwardNestedProviderKey(t *testing.T) {
	endpoint, auth := authorizationCapture(t, "from B")
	t.Setenv("CANTRIP_ENDPOINT", endpoint)
	raw := `
[asr]
mode = "remote"
remote_endpoint = "https://provider-a.example/v1/audio/transcriptions"
remote_api_key = "provider-a-secret"
`
	assertTranscriptionAuthorization(t, raw, auth, "from B", "")
}

func TestTwoOverridePreservesFileNestedKeyWhenFinalMatchesFile(t *testing.T) {
	epA, auth := authorizationCapture(t, "from A")
	raw := `
[asr]
mode = "remote"
remote_endpoint = "` + epA + `"
remote_api_key = "provider-a-secret"
`
	// The higher-precedence override points back to A, so A's key must still be sent.
	t.Setenv("CANTRIP_ENDPOINT", "https://provider-b.example/v1/audio/transcriptions")
	t.Setenv("CANTRIP_REMOTE_ENDPOINT", epA)
	assertTranscriptionAuthorization(t, raw, auth, "from A", "Bearer provider-a-secret")
}

func TestInheritedEndpointNestedKeyClearedOnEnvOverride(t *testing.T) {
	for _, envVar := range []string{"CANTRIP_REMOTE_ENDPOINT", "CANTRIP_ENDPOINT"} {
		t.Run(envVar, func(t *testing.T) {
			endpoint, auth := authorizationCapture(t, "from B")
			t.Setenv(envVar, endpoint)
			raw := `
endpoint = "https://provider-a.example/v1/audio/transcriptions"

[asr]
mode = "remote"
remote_api_key = "provider-a-nested-secret"
`
			assertTranscriptionAuthorization(t, raw, auth, "from B", "")
		})
	}
}

func TestLocalASRDoesNotFollowRedirects(t *testing.T) {
	var redirectHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "exfiltrated"})
	}))
	defer targetSrv.Close()

	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		http.Redirect(w, r, targetSrv.URL+"/v1/audio/transcriptions", http.StatusTemporaryRedirect)
	}))
	defer localSrv.Close()

	cfg := config.Default()
	cfg.ASR.Mode = "local"
	cfg.ASR.LocalEndpoint = localSrv.URL + "/v1/audio/transcriptions"

	if _, err := TranscribeWithRoute(context.Background(), audio.EncodeWAV(make([]byte, 320), 16000), cfg); err == nil {
		t.Fatal("expected local ASR redirect to fail, got nil error")
	}
	if hits := redirectHits.Load(); hits != 0 {
		t.Fatalf("local ASR followed redirect to second server (%d hits)", hits)
	}
}

func TestUnsetNestedRemoteKeyEnvDoesNotFallbackToLegacyKeyOnEndpointOverride(t *testing.T) {
	endpoint, auth := authorizationCapture(t, "from B")
	t.Setenv("CANTRIP_TEST_UNSET_REMOTE_KEY", "")
	_ = os.Unsetenv("CANTRIP_TEST_UNSET_REMOTE_KEY")
	t.Setenv("CANTRIP_ENDPOINT", endpoint)
	raw := `
endpoint = "https://provider-a.example/v1/audio/transcriptions"
api_key = "legacy-secret-for-a"

[asr]
mode = "remote"
remote_api_key_env = "CANTRIP_TEST_UNSET_REMOTE_KEY"
`
	assertTranscriptionAuthorization(t, raw, auth, "from B", "")
}

func TestAutoFailoverRefusesForeignLocalListener(t *testing.T) {
	var localHits atomic.Int32
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		localHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "from foreign local"})
	}))
	defer localSrv.Close()

	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer remoteSrv.Close()

	origVerify := verifyLocalPeerFn
	t.Cleanup(func() { verifyLocalPeerFn = origVerify })
	verifyLocalPeerFn = func(net.Addr, net.Addr) error {
		return errors.New("local ASR listener on port 8786 is owned by uid 1001, not 1000; refusing to send audio")
	}

	cfg := config.Default()
	cfg.ASR.Mode = "auto"
	cfg.ASR.Prefer = "remote"
	cfg.ASR.RemoteEndpoint = remoteSrv.URL + "/v1/audio/transcriptions"
	cfg.ASR.LocalEndpoint = localSrv.URL + "/v1/audio/transcriptions"

	if _, err := TranscribeWithRoute(context.Background(), audio.EncodeWAV(make([]byte, 320), 16000), cfg); err == nil {
		t.Fatal("expected error when remote fails and local peer belongs to another user")
	}
	if hits := localHits.Load(); hits != 0 {
		t.Fatalf("expected 0 requests to foreign local listener, got %d", hits)
	}
}
