package platform

import (
	"bufio"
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

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mm")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func startFakeHost(t *testing.T, handler func(conn net.Conn, req map[string]string)) string {
	t.Helper()
	sock := filepath.Join(shortTempDir(t), "h.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen fake host: %v", err)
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
				var req map[string]string
				if err := json.Unmarshal(line, &req); err != nil {
					return
				}
				handler(c, req)
			}(conn)
		}
	}()
	return sock
}

func TestHostClientTargetAndHotkeyAck(t *testing.T) {
	sock := startFakeHost(t, func(conn net.Conn, req map[string]string) {
		switch req["action"] {
		case "target":
			resp, _ := json.Marshal(Target{Monitor: "Built-in", Rect: []float64{10, 20, 800, 600}, Radius: 12})
			_, _ = conn.Write(append(resp, '\n'))
		case "hotkey":
			if req["hotkey"] == "BAD + KEY" {
				_, _ = conn.Write([]byte(`{"ok":false,"error":"unknown hotkey token"}` + "\n"))
				return
			}
			_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
		}
	})

	tgt, err := QueryHostTarget(sock, "window")
	if err != nil {
		t.Fatalf("QueryHostTarget: %v", err)
	}
	if tgt.Monitor != "Built-in" || len(tgt.Rect) != 4 || tgt.Rect[2] != 800 {
		t.Fatalf("unexpected target: %+v", tgt)
	}

	if err := SyncHostHotkey(sock, "CTRL + SPACE"); err != nil {
		t.Fatalf("SyncHostHotkey valid failed: %v", err)
	}
	if err := SyncHostHotkey(sock, "BAD + KEY"); err == nil {
		t.Fatal("expected SyncHostHotkey to fail on error ack")
	}
}

func TestHostClientSyncHotkeyFailsOnMissingAck(t *testing.T) {
	sock := startFakeHost(t, func(conn net.Conn, _ map[string]string) {
		// Close immediately without writing an ack
	})
	if err := SyncHostHotkey(sock, "CTRL + SPACE"); err == nil {
		t.Fatal("expected error when host closes without ack")
	}
}

func TestCaptureHostDestinationRequiresLiveMatchingHost(t *testing.T) {
	missingSock := filepath.Join(shortTempDir(t), "missing.sock")
	if token, err := captureHostDestination(context.Background(), missingSock); token != "" || !IsHostAbsentErr(err) {
		t.Fatalf("missing host: token=%q err=%v", token, err)
	}
	for _, reply := range []string{`{"ok":true}`, `{"ok":false,"error":"Accessibility permission is unavailable"}`, `{"ok":true,"destination":"stop-token"}`} {
		sock := startFakeHost(t, func(conn net.Conn, req map[string]string) {
			if req["action"] == "capture_destination" {
				_, _ = io.WriteString(conn, reply+"\n")
			}
		})
		token, err := captureHostDestination(context.Background(), sock)
		if reply == `{"ok":true,"destination":"stop-token"}` {
			if err != nil || token != "stop-token" {
				t.Fatalf("matching host: token=%q err=%v", token, err)
			}
		} else if err == nil || token != "" {
			t.Fatalf("must refuse ack without a Stop identity: token=%q err=%v", token, err)
		}
	}
}

func TestSendHostPasteFrameLimit(t *testing.T) {
	missingSock := filepath.Join(shortTempDir(t), "missing.sock")
	if restored, err := sendHostPaste(missingSock, "stop-token", "hello"); restored != nil || err == nil {
		t.Fatalf("missing host: restored=%v err=%v", restored, err)
	}

	// Exact MaxHostFrameBytes payload -> accepted; MaxHostFrameBytes+1 -> rejected before dialing.
	receivedExactCh := make(chan string, 1)
	exactSock := startFakeHost(t, func(conn net.Conn, req map[string]string) {
		receivedExactCh <- req["text"]
		_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
	})
	probeFrame, err := json.Marshal(map[string]string{
		"action":               "paste_guarded",
		"destination":          "stop-token",
		"text":                 "",
		"dispatch_deadline_ms": strconv.FormatInt(time.Now().UnixMilli(), 10),
	})
	if err != nil {
		t.Fatal(err)
	}
	overhead := len(probeFrame) + 1 // +1 for trailing '\n'
	atLimit := strings.Repeat("a", MaxHostFrameBytes-overhead)
	if _, err := sendHostPaste(exactSock, "stop-token", atLimit); err != nil {
		t.Fatalf("payload of exact MaxHostFrameBytes should succeed: %v", err)
	}
	select {
	case got := <-receivedExactCh:
		if len(got) != len(atLimit) {
			t.Fatalf("host received len %d, want %d", len(got), len(atLimit))
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for exact-limit paste text")
	}

	origDial := dialUnixFn
	dialCalled := false
	dialUnixFn = func(s string, d time.Duration) (net.Conn, error) {
		dialCalled = true
		return origDial(s, d)
	}
	overLimit := atLimit + "x"
	_, err = sendHostPaste(exactSock, "stop-token", overLimit)
	dialUnixFn = origDial
	if !errors.Is(err, ErrFrameTooLarge) || dialCalled {
		t.Fatalf("oversized paste must fail before dialing: dialed=%t err=%v", dialCalled, err)
	}
}

func TestSendHostPasteLostAckDoesNotResend(t *testing.T) {
	requests := make(chan map[string]string, 2)
	sock := startFakeHost(t, func(_ net.Conn, req map[string]string) { requests <- req })
	dialCount := 0
	dial := dialUnixFn
	dialUnixFn = func(path string, timeout time.Duration) (net.Conn, error) {
		dialCount++
		return dial(path, timeout)
	}
	t.Cleanup(func() { dialUnixFn = dial })
	if restored, err := sendHostPaste(sock, "stop-token", "once only"); restored != nil || err == nil || dialCount != 1 {
		t.Fatalf("lost ack: restored=%v err=%v dials=%d", restored, err, dialCount)
	}
	select {
	case req := <-requests:
		if req["action"] != "paste_guarded" || req["destination"] != "stop-token" || req["text"] != "once only" {
			t.Fatalf("unexpected paste request: %v", req)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the paste request with a lost ack")
	}
}

func TestSendHostPasteReportsRestorationSeparately(t *testing.T) {
	for _, tc := range []struct {
		name, reply, wantError string
		wantValue              bool
	}{
		{name: "restored", reply: `{"ok":true}`, wantValue: true},
		{name: "skipped", reply: `{"ok":true,"skipped":true}`},
		{name: "failed", reply: `{"ok":false,"error":"clipboard restore failed"}`, wantValue: true, wantError: "clipboard restore failed"},
		{name: "unconfirmed", wantValue: true, wantError: "restoration unconfirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			sock := startFakeHost(t, func(conn net.Conn, _ map[string]string) {
				_, _ = io.WriteString(conn, `{"ok":false,"error":"destination changed","restore_pending":true}`+"\n")
				<-release
				if tc.reply != "" {
					_, _ = io.WriteString(conn, tc.reply+"\n")
				}
			})
			restored, err := sendHostPaste(sock, "stop-token", "hello")
			close(release)
			if restored == nil || err == nil || !strings.Contains(err.Error(), "destination changed") {
				t.Fatalf("late refusal must return before restoration: restored=%v err=%v", restored, err)
			}
			failure, ok := <-restored
			if ok != tc.wantValue {
				t.Fatalf("restoration value present = %t, want %t", ok, tc.wantValue)
			}
			if tc.wantError == "" && failure != nil {
				t.Fatalf("unexpected restoration error: %v", failure)
			}
			if tc.wantError != "" && (failure == nil || !strings.Contains(failure.Error(), tc.wantError)) {
				t.Fatalf("restoration error = %v, want %q", failure, tc.wantError)
			}
		})
	}
}

func TestHostClientAckLineLengthBoundary(t *testing.T) {
	// Valid JSON padded with spaces just within maxAckLineBytes succeeds
	base := `{"ok":true}`
	atCap := strings.Repeat(" ", maxAckLineBytes-len(base)-1) + base + "\n"
	okSock := startFakeHost(t, func(conn net.Conn, _ map[string]string) {
		_, _ = conn.Write([]byte(atCap))
	})
	if err := SyncHostHotkey(okSock, "CTRL + SPACE"); err != nil {
		t.Fatalf("valid JSON at exact maxAckLineBytes should succeed, got %v", err)
	}

	// Valid JSON padded 1 byte over maxAckLineBytes is rejected by the cap
	overCap := strings.Repeat(" ", maxAckLineBytes-len(base)) + base + "\n"
	overSock := startFakeHost(t, func(conn net.Conn, _ map[string]string) {
		_, _ = conn.Write([]byte(overCap))
	})
	if err := SyncHostHotkey(overSock, "CTRL + SPACE"); err == nil {
		t.Fatal("expected error for valid JSON 1 byte over maxAckLineBytes")
	}
}

type partialWriteConn struct {
	net.Conn
	acceptBytes int
	writeErr    error
}

func (c *partialWriteConn) Write(p []byte) (int, error) {
	n := c.acceptBytes
	if n > len(p) {
		n = len(p)
	}
	return n, c.writeErr
}

func (c *partialWriteConn) Close() error                { return nil }
func (c *partialWriteConn) SetDeadline(time.Time) error { return nil }

func TestSendHostPasteWriteFailure(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "p.sock")
	origDial := dialUnixFn
	t.Cleanup(func() { dialUnixFn = origDial })

	for _, accepted := range []int{0, 5} {
		dials := 0
		dialUnixFn = func(string, time.Duration) (net.Conn, error) {
			dials++
			return &partialWriteConn{acceptBytes: accepted, writeErr: io.ErrShortWrite}, nil
		}
		if restored, err := sendHostPaste(sock, "stop-token", "hello"); restored != nil || !errors.Is(err, io.ErrShortWrite) || dials != 1 {
			t.Fatalf("write failure after %d bytes: restored=%v err=%v dials=%d", accepted, restored, err, dials)
		}
	}
}

func TestIsHostAbsentErrDistinguishesDialFromValidation(t *testing.T) {
	// Dial ENOENT (socket file does not exist inside a valid 0700 dir) -> host absent (true)
	missingSock := filepath.Join(shortTempDir(t), "absent.sock")
	if _, err := sendHostPaste(missingSock, "stop-token", "hi"); !IsHostAbsentErr(err) {
		t.Fatalf("dial ENOENT must report host absent: %v", err)
	}

	// Non-dial error wrapping os.ErrNotExist (e.g. validation error) -> NOT host absent (false)
	valErr := errors.Join(errors.New("validation failed"), os.ErrNotExist)
	if IsHostAbsentErr(valErr) {
		t.Fatalf("validation error wrapping ENOENT must NOT match IsHostAbsentErr: %v", valErr)
	}

	// Non-clean traversal socket path -> validation error, NOT host absent
	dirtySock := shortTempDir(t) + "/sub/../host.sock"
	if _, err := sendHostPaste(dirtySock, "stop-token", "hi"); err == nil || IsHostAbsentErr(err) {
		t.Fatalf("non-clean socket path must fail validation without reporting host absent: %v", err)
	}
}

type cannedAckConn struct {
	net.Conn
	reply []byte
	pos   int
}

func (c *cannedAckConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *cannedAckConn) Read(p []byte) (int, error) {
	if c.pos >= len(c.reply) {
		return 0, io.EOF
	}
	n := copy(p, c.reply[c.pos:])
	c.pos += n
	return n, nil
}
func (c *cannedAckConn) Close() error                { return nil }
func (c *cannedAckConn) SetDeadline(time.Time) error { return nil }

func TestSendHostPasteRejectsMalformedAckAndUnknownDestination(t *testing.T) {
	sock := filepath.Join(shortTempDir(t), "p.sock")
	origDial := dialUnixFn
	t.Cleanup(func() { dialUnixFn = origDial })

	for _, badAck := range []string{"not-json\n", "{}\n", "{\"ok\":null}\n"} {
		dialUnixFn = func(string, time.Duration) (net.Conn, error) {
			return &cannedAckConn{reply: []byte(badAck)}, nil
		}
		if restored, err := sendHostPaste(sock, "stop-token", "hello"); restored != nil || err == nil {
			t.Fatalf("malformed paste ack %q: restored=%v err=%v", badAck, restored, err)
		}
	}
	dialUnixFn = func(string, time.Duration) (net.Conn, error) {
		t.Fatal("must not dial without a Stop destination")
		return nil, nil
	}
	if _, err := sendHostPaste(sock, "", ""); err == nil {
		t.Fatal("expected unknown destination refusal even for empty text")
	}
}
