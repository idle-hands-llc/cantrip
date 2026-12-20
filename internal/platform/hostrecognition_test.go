//go:build linux || darwin

package platform

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func recognitionTestListener(t *testing.T) *net.UnixListener {
	t.Helper()
	// Darwin bounds Unix socket paths to 103 bytes; use a short, owner-only directory.
	dir, err := os.MkdirTemp("/tmp", "cantrip-asr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "host.sock")
	t.Setenv("CANTRIP_HOST_SOCK", path)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if err := listener.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return listener
}

func TestHostRecognitionFrames(t *testing.T) {
	wav := []byte("RIFF\x00\nfixture")
	long := strings.Repeat("字", 4096)
	for _, tc := range []struct {
		name, action string
		wav          []byte
		response     string
		wantState    string
		wantText     string
		wantErr      bool
	}{
		{"health", "asr_health", nil, `{"state":"loading"}` + "\n", "loading", "", false},
		{"large result", "asr_transcribe", wav, `{"text":"` + long + `"}` + "\n", "", long, false},
		{"model error", "asr_transcribe", wav, `{"state":"unsupported_model"}` + "\n", "unsupported_model", "", false},
		{"truncated result", "asr_transcribe", wav, `{"text":"no newline"}`, "", "", true},
		{"oversize result", "asr_transcribe", wav, `{"text":"` + strings.Repeat("x", 1<<20) + `"}` + "\n", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener := recognitionTestListener(t)
			peerDone := make(chan error, 1)
			go func() {
				conn, err := listener.AcceptUnix()
				if err != nil {
					peerDone <- err
					return
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				r := bufio.NewReader(conn)
				line, err := ReadLineBounded(r, MaxHostFrameBytes)
				var req map[string]string
				if err == nil {
					err = json.Unmarshal(line, &req)
				}
				if err != nil || req["action"] != tc.action || req["model"] != "fixture" || req["deadline_ms"] == "" {
					t.Errorf("invalid control request %q: %v", line, err)
					peerDone <- errors.New("bad request")
					return
				}
				if tc.wav != nil {
					body := make([]byte, len(tc.wav))
					_, err = io.ReadFull(r, body)
					if err != nil || !bytes.Equal(body, tc.wav) || req["wav_bytes"] != strconv.Itoa(len(body)) {
						t.Errorf("invalid WAV payload %x: %v", body, err)
						peerDone <- errors.New("bad WAV")
						return
					}
				}
				// Write the result in fragments, including the terminating newline separately.
				if _, err = io.WriteString(conn, tc.response[:5]); err == nil {
					_, err = io.WriteString(conn, tc.response[5:])
				}
				peerDone <- err
			}()
			reply, err := requestHostRecognition(context.Background(), tc.action, "fixture", tc.wav, 2*time.Second)
			text := ""
			if reply.Text != nil {
				text = *reply.Text
			}
			if (err != nil) != tc.wantErr || reply.State != tc.wantState || text != tc.wantText {
				t.Errorf("state=%q text bytes=%d error=%v", reply.State, len(text), err)
			}
			if err := <-peerDone; err != nil && !tc.wantErr {
				t.Fatal(err)
			}
		})
	}
}

func TestHostRecognitionRejectsOversizeAudioBeforeDial(t *testing.T) {
	t.Setenv("CANTRIP_HOST_SOCK", filepath.Join(t.TempDir(), "missing.sock"))
	_, err := TranscribeHost(context.Background(), "fixture", make([]byte, (64<<20)+1), time.Second)
	if !errors.Is(err, ErrHostRecognitionAudioSize) {
		t.Fatalf("expected audio limit error before dial, got %v", err)
	}
}

func TestHostRecognitionClosesOnCancellation(t *testing.T) {
	for _, phase := range []string{"transfer", "inference", "timeout"} {
		t.Run(phase, func(t *testing.T) {
			listener := recognitionTestListener(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			wav := make([]byte, 10)
			if phase == "transfer" {
				wav = make([]byte, 4<<20) // Much larger than the socket buffer.
			}
			timeout, want := 2*time.Second, context.Canceled
			if phase == "timeout" {
				timeout, want = 100*time.Millisecond, context.DeadlineExceeded
			}
			done := make(chan error, 1)
			go func() {
				_, err := requestHostRecognition(ctx, "asr_transcribe", "fixture", wav, timeout)
				done <- err
			}()
			conn, err := listener.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			r := bufio.NewReader(conn)
			if _, err := ReadLineBounded(r, MaxHostFrameBytes); err != nil {
				t.Fatal(err)
			}
			if phase != "transfer" {
				if _, err := io.CopyN(io.Discard, r, int64(len(wav))); err != nil {
					t.Fatal(err)
				}
			}
			if phase != "timeout" {
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) {
					t.Fatalf("got error %v, want %v", err, want)
				}
			case <-time.After(time.Second):
				t.Fatal("recognition connection did not close promptly")
			}
			if n, err := io.Copy(io.Discard, r); err != nil || (phase == "transfer" && n >= int64(len(wav))) {
				t.Fatalf("expected EOF without a completed transfer after cancellation: bytes=%d err=%v", n, err)
			}
		})
	}
}
