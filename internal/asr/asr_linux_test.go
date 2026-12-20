//go:build linux

package asr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
)

func TestLinuxOwnUIDLoopbackListenerAllowedAndTranscribed(t *testing.T) {
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "owned local ok"})
	}))
	defer localSrv.Close()

	cfg := config.Default()
	cfg.ASR.Mode = "local"
	cfg.ASR.LocalEndpoint = localSrv.URL + "/v1/audio/transcriptions"
	res, err := TranscribeWithRoute(context.Background(), audio.EncodeWAV(make([]byte, 320), 16000), cfg)
	if err != nil {
		t.Fatalf("TranscribeWithRoute failed against own-uid loopback listener: %v", err)
	}
	if res.Text != "owned local ok" || res.Kind != "local" {
		t.Fatalf("unexpected result: %+v", res)
	}
}
