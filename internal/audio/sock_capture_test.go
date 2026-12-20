package audio

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mm")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func startFakeAudioHost(t *testing.T, handler func(conn net.Conn, rate int)) string {
	t.Helper()
	sock := filepath.Join(shortTempDir(t), "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen fake audio host: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				line, err := bufio.NewReader(c).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					SampleRate int `json:"sample_rate"`
				}
				_ = json.Unmarshal(line, &req)
				handler(c, req.SampleRate)
			}(conn)
		}
	}()
	return sock
}

func TestStartSocketCaptureReadyHandshakeAndPCM(t *testing.T) {
	wantPCM := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	rateCh := make(chan int, 1)
	sock := startFakeAudioHost(t, func(conn net.Conn, rate int) {
		rateCh <- rate
		_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
		_, _ = conn.Write(wantPCM)
	})

	stream, err := StartSocketCapture(sock, 16000)
	if err != nil {
		t.Fatalf("StartSocketCapture: %v", err)
	}
	defer func() {
		stream.Stop()
		_ = stream.Close()
	}()

	got, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	select {
	case gotRate := <-rateCh:
		if gotRate != 16000 {
			t.Fatalf("host received sample_rate=%d, want 16000", gotRate)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for sample rate")
	}
	if !bytes.Equal(got, wantPCM) {
		t.Fatalf("got PCM %v, want %v", got, wantPCM)
	}
}

func TestStartSocketCaptureRefusesErrorPrematureEOFAndOverlongHandshake(t *testing.T) {
	errSock := startFakeAudioHost(t, func(conn net.Conn, _ int) {
		_, _ = conn.Write([]byte(`{"ok":false,"error":"microphone permission denied"}` + "\n"))
	})
	if _, err := StartSocketCapture(errSock, 16000); err == nil {
		t.Fatal("expected error when host reports ok:false")
	}

	eofSock := startFakeAudioHost(t, func(conn net.Conn, _ int) {
		// Close without sending handshake
	})
	if _, err := StartSocketCapture(eofSock, 16000); err == nil {
		t.Fatal("expected error when host closes before handshake")
	}

	base := `{"ok":true}`
	atCap := strings.Repeat(" ", maxCaptureHandshakeBytes-len(base)-1) + base + "\n"
	atCapSock := startFakeAudioHost(t, func(conn net.Conn, _ int) {
		_, _ = conn.Write([]byte(atCap))
	})
	if st, err := StartSocketCapture(atCapSock, 16000); err != nil {
		t.Fatalf("valid JSON handshake at exact cap should succeed, got %v", err)
	} else {
		st.Stop()
		_ = st.Close()
	}

	overCap := strings.Repeat(" ", maxCaptureHandshakeBytes-len(base)) + base + "\n"
	overlongSock := startFakeAudioHost(t, func(conn net.Conn, _ int) {
		_, _ = conn.Write([]byte(overCap))
	})
	if _, err := StartSocketCapture(overlongSock, 16000); err == nil {
		t.Fatal("expected error for valid JSON handshake 1 byte over cap")
	}
}
