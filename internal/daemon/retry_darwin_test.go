package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func TestStopAndRetryUseMacHostRecognition(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "cantrip-retry-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "host.sock")
	t.Setenv("CANTRIP_HOST_SOCK", path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	defer func() { _ = listener.Close(); <-finished }()
	go func() {
		defer close(finished)
		var failedWAV []byte
		for i, reply := range []string{`{"text":"first dictation"}`, `{"state":"recognition_error"}`, `{"text":"retried dictation"}`} {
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
				if err != nil || json.Unmarshal(line, &req) != nil || req["action"] != "asr_transcribe" {
					t.Errorf("expected recognition request, %v", err)
					return
				}
				size, err := strconv.Atoi(req["wav_bytes"])
				if err != nil || size <= 0 || size > 64000 {
					t.Errorf("unexpected WAV request size %d, %v", size, err)
					return
				}
				wav := make([]byte, size)
				if _, err := io.ReadFull(r, wav); err != nil {
					t.Errorf("reading WAV: %v", err)
					return
				}
				if _, ok := audio.RecordedWAVDuration(wav); !ok {
					t.Error("host did not receive a valid WAV")
				}
				if i == 1 {
					failedWAV = wav
				} else if i == 2 && !bytes.Equal(wav, failedWAV) {
					t.Error("retry did not send the same WAV")
				}
				_, _ = io.WriteString(conn, reply+"\n")
			}()
		}
	}()

	d, done := newRetryTestDaemon(t)
	d.cfg.ASR.Mode = "local"
	d.cfg.ASR.LocalEndpoint = platform.DefaultLocalASREndpoint // Use the fixture host socket above.
	d.cfg.HTTPTimeoutSec = 1
	d.transcribeRouteFn = asr.TranscribeWithRoute
	var pasted, copied string
	d.pasteFn = func(text, _ string, _ platform.Destination) (<-chan error, error) { pasted = text; return nil, nil }
	d.copyFn = func(_ context.Context, text string) error { copied = text; return nil }
	stopRetryTestDictation(t, d, synthSpeech(8000))
	waitForRetryTestWorker(t, done)
	if status := d.HandleCommand("status").State; status.LastASRKind != "local" || pasted != "first dictation" {
		t.Fatalf("host dictation state=%+v pasted=%q", status, pasted)
	}
	stopRetryTestDictation(t, d, synthTone(8000, 880))
	waitForRetryTestWorker(t, done)
	if status := d.HandleCommand("status").State; !strings.Contains(status.LastError, "cantrip retry") {
		t.Fatalf("recognition failure did not leave audio for retry: %+v", status)
	}
	if res := d.HandleCommand("retry"); !res.OK {
		t.Fatalf("retry: %+v", res)
	}
	waitForRetryTestWorker(t, done)
	if copied != "retried dictation" || pasted != "first dictation" {
		t.Fatalf("copy or paste did not preserve successful text: copied=%q pasted=%q", copied, pasted)
	}
}
