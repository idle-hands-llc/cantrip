package asr

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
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
)

const chunkTestRate = 1000

func TestTranscribeWithRouteBoundsAndJoinsSequentialRequests(t *testing.T) {
	clearCantripEnv(t)
	for _, tc := range []struct {
		name        string
		cap, millis int
		texts       []string
		want        string
	}{
		{"default", 60, 141520, []string{"  First, repeat.", "", "repeat. Last!  "}, "First, repeat. repeat. Last!"},
		{"override", 30, 71520, []string{" First, repeat.\n", " \t\u2003\n", "repeat. Last!"}, "First, repeat. repeat. Last!"},
		{"all blank digital silence", 30, 71520, []string{"", " \t\u2003\n", ""}, ""},
		{"unchanged short take", 60, 720, []string{"  Short.  "}, "Short."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wav := chunkTestWAV(tc.millis, tc.cap)
			if tc.want == "" {
				clear(wav[44:])
			}
			var active, seen, backupHits atomic.Int32
			pieces := make(chan []byte, len(tc.texts))
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if active.Add(1) != 1 {
					t.Error("overlapping ASR requests")
				}
				defer active.Add(-1)
				i := int(seen.Add(1)) - 1
				piece, ok := readChunkRequest(t, w, r, tc.cap)
				if !ok {
					return
				}
				if i >= len(tc.texts) {
					t.Error("extra request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.FormValue("model") != "remote-whisper" || r.FormValue("language") != "fr" ||
					r.FormValue("prompt") != "fixture vocabulary" || r.FormValue("response_format") != "json" ||
					r.Header.Get("Authorization") != "Bearer fixture-key" {
					t.Error("ASR request did not retain configured fields")
				}
				pieces <- piece
				time.Sleep(5 * time.Millisecond) // Give an eager next request time to overlap.
				_ = json.NewEncoder(w).Encode(map[string]string{"text": tc.texts[i]})
			}))
			defer primary.Close()
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				backupHits.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer backup.Close()

			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(cfgPath, []byte("[asr]\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.cap == 30 {
				if err := config.UpdateKey(cfgPath, "asr.chunk_seconds", "30"); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := config.Load(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			cfg.ASR.Mode, cfg.ASR.Prefer = "auto", "remote"
			cfg.ASR.RemoteEndpoint, cfg.ASR.LocalEndpoint = primary.URL, backup.URL
			cfg.ASR.RemoteModel, cfg.ASR.RemoteAPIKey = "remote-whisper", "fixture-key"
			cfg.Language, cfg.Vocabulary = "fr", []string{"fixture vocabulary"}
			got, err := TranscribeWithRoute(context.Background(), wav, cfg)
			want := Result{Text: tc.want, Kind: "remote", Endpoint: primary.URL, Model: "remote-whisper"}
			if err != nil || got != want || backupHits.Load() != 0 || int(seen.Load()) != len(tc.texts) {
				t.Fatalf("result = %+v, %v; primary requests = %d, backup requests = %d", got, err, seen.Load(), backupHits.Load())
			}
			var joined []byte
			for i := range tc.texts {
				piece := <-pieces
				if len(tc.texts) == 1 && !bytes.Equal(piece, wav) {
					t.Fatal("short WAV changed")
				}
				if i == 1 && tc.want != "" && !bytes.Equal(piece[44:], bytes.Repeat([]byte{17, 0}, (len(piece)-44)/2)) {
					t.Fatal("middle request should be the quiet, nonzero section")
				}
				joined = append(joined, piece[44:]...)
			}
			if !bytes.Equal(joined, wav[44:]) {
				t.Fatal("requests did not deliver exact PCM in order")
			}
		})
	}
}

func TestTranscribeWithRouteRestartsOnLaterRequestError(t *testing.T) {
	for _, tc := range []struct {
		name, body, summary string
		status              int
	}{
		{"HTTP error", "private body", "HTTP 500", 500},
		{"malformed JSON", "private body", "invalid JSON response", 200},
		{"missing text", `{"detail":"private body"}`, "missing required text", 200},
		{"null text", `{"text":null}`, "missing required text", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var primaryHits, backupHits atomic.Int32
			first, second := make(chan []byte, 1), make(chan []byte, 1)
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := primaryHits.Add(1)
				piece, ok := readChunkRequest(t, w, r, 60)
				if !ok {
					return
				}
				if r.Header.Get("Authorization") != "" || r.FormValue("model") != "local-model" {
					t.Error("unexpected primary credentials or model")
				}
				switch i {
				case 1:
					first <- piece
					_, _ = io.WriteString(w, `{"text":"discard these words"}`)
				case 2:
					second <- piece
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				default:
					t.Error("primary continued after an error")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer primary.Close()
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := backupHits.Add(1)
				piece, ok := readChunkRequest(t, w, r, 60)
				if !ok {
					return
				}
				if r.Header.Get("Authorization") != "Bearer private key" || r.FormValue("model") != "backup-model" {
					t.Error("unexpected backup credentials or model")
				}
				switch i {
				case 1, 2:
					want := first
					if i == 2 {
						want = second
					}
					select {
					case fromPrimary := <-want:
						if !bytes.Equal(piece, fromPrimary) {
							t.Error("backup did not reuse boundaries from the beginning")
						}
					default:
						t.Error("backup ran before primary failed")
					}
					_, _ = io.WriteString(w, `{"text":"backup."}`)
				case 3:
					_, _ = io.WriteString(w, `{"text":"Complete!"}`)
				default:
					t.Error("unexpected extra backup request")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer backup.Close()

			cfg := config.Default()
			cfg.ASR.Mode, cfg.ASR.Prefer = "auto", "local"
			cfg.ASR.LocalEndpoint, cfg.ASR.LocalModel = primary.URL+"?q=private-query", "local-model"
			cfg.ASR.RemoteEndpoint, cfg.ASR.RemoteModel, cfg.ASR.RemoteAPIKey = backup.URL, "backup-model", "private key"
			wav := chunkTestWAV(141520, 0)
			got, err := TranscribeWithRoute(context.Background(), wav, cfg)
			want := Result{Text: "backup. backup. Complete!", Kind: "remote", Endpoint: backup.URL, Model: "backup-model", Fallback: true}
			if err != nil || got != want || primaryHits.Load() != 2 || backupHits.Load() != 3 {
				t.Fatalf("result = %+v, %v; primary requests = %d, backup requests = %d", got, err, primaryHits.Load(), backupHits.Load())
			}

			primaryHits.Store(0)
			cfg.ASR.Mode = "local"
			got, err = TranscribeWithRoute(context.Background(), wav, cfg)
			if err == nil || got != (Result{}) || primaryHits.Load() != 2 || backupHits.Load() != 3 {
				t.Fatalf("local-only result = %+v, %v; primary requests = %d, backup requests = %d", got, err, primaryHits.Load(), backupHits.Load())
			}
			summary := err.Error()
			if !strings.Contains(summary, tc.summary) || strings.Contains(summary, "private") || strings.Contains(summary, primary.URL) {
				t.Errorf("unexpected error summary: %q", summary)
			}
		})
	}
}

func TestTranscribeWithRouteStopsLongTakeOnCallerCancellationOrDeadline(t *testing.T) {
	for _, wantErr := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(wantErr.Error(), func(t *testing.T) {
			var primaryHits, backupHits atomic.Int32
			entered := make(chan struct{}, 1)
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := primaryHits.Add(1)
				if _, ok := readChunkRequest(t, w, r, 60); !ok {
					return
				}
				switch i {
				case 1:
					_, _ = io.WriteString(w, `{"text":"do not deliver this"}`)
				case 2:
					entered <- struct{}{}
					<-r.Context().Done()
				default:
					t.Error("ASR continued after interruption")
				}
			}))
			defer primary.Close()
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				backupHits.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer backup.Close()
			cfg := config.Default()
			cfg.ASR.Prefer = "remote"
			cfg.ASR.RemoteEndpoint, cfg.ASR.LocalEndpoint = primary.URL, backup.URL
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if wantErr == context.Canceled {
				go func() {
					select {
					case <-entered:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			got, err := TranscribeWithRoute(ctx, chunkTestWAV(141520, 0), cfg)
			if !errors.Is(err, wantErr) || got != (Result{}) || primaryHits.Load() != 2 || backupHits.Load() != 0 {
				t.Fatalf("result = %+v, %v; primary requests = %d, backup requests = %d", got, err, primaryHits.Load(), backupHits.Load())
			}
		})
	}
}

func TestTranscribeWithRoutePreservesRemoteMultipartOnRedirect(t *testing.T) {
	wav := chunkTestWAV(720, 0)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		piece, ok := readChunkRequest(t, w, r, 60)
		if !ok {
			return
		}
		if r.Method != http.MethodPost || !bytes.Equal(piece, wav) {
			t.Error("unexpected multipart upload after redirect")
		}
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/recognize", http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.WriteString(w, `{"text":"Complete."}`)
	}))
	defer server.Close()
	cfg := config.Default()
	cfg.ASR.Mode, cfg.ASR.RemoteEndpoint = "remote", server.URL+"/start"
	got, err := TranscribeWithRoute(context.Background(), wav, cfg)
	if err != nil || got.Text != "Complete." || hits.Load() != 2 {
		t.Fatalf("result = %+v, %v; requests = %d", got, err, hits.Load())
	}
}

func TestTranscribeWithRouteRejectsMalformedWAVBeforeAnyRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.ASR.LocalEndpoint, cfg.ASR.RemoteEndpoint = srv.URL, srv.URL
	wav := audio.EncodeWAV(make([]byte, 320), 16000)
	wav[22] = 2 // unsupported stereo header
	got, err := TranscribeWithRoute(context.Background(), wav, cfg)
	if err == nil || !strings.Contains(TranscriptionErrorSummary(err), "invalid recording WAV") || got != (Result{}) || hits.Load() != 0 {
		t.Fatalf("result = %+v, %v; requests = %d", got, err, hits.Load())
	}
}

func chunkTestWAV(millis, quietAfter int) []byte {
	pcm := make([]byte, millis*chunkTestRate/1000*2)
	for i := range len(pcm) / 2 {
		v := int16(3000)
		if i%(i/chunkTestRate+7) < 3 {
			v = -v
		}
		if quietAfter > 0 && i >= quietAfter*chunkTestRate && i < 2*quietAfter*chunkTestRate {
			v = 17
		}
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(v))
	}
	return audio.EncodeWAV(pcm, chunkTestRate)
}

func readChunkRequest(t *testing.T, w http.ResponseWriter, r *http.Request, cap int) ([]byte, bool) {
	t.Helper()
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		t.Errorf("invalid multipart request: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		t.Errorf("missing WAV upload: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	defer f.Close()
	piece, err := io.ReadAll(f)
	sec, valid := audio.RecordedWAVDuration(piece)
	if err != nil || !valid || sec > float64(cap) || int(binary.LittleEndian.Uint32(piece[24:28])) != chunkTestRate {
		t.Errorf("unexpected WAV upload: duration %.3fs, cap %ds, valid %t, read error %v", sec, cap, valid, err)
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil, false
	}
	return piece, true
}
