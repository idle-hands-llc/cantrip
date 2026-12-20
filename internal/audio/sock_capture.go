package audio

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

const maxCaptureHandshakeBytes = 8 * 1024

type captureHandshake struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type sockStream struct {
	conn net.Conn
	r    io.Reader
	once sync.Once
}

func (s *sockStream) Read(p []byte) (int, error) { return s.r.Read(p) }
func (s *sockStream) Stop()                      { s.once.Do(func() { _ = s.conn.Close() }) }
func (s *sockStream) Close() error {
	var err error
	s.once.Do(func() { err = s.conn.Close() })
	return err
}

// StartSocketCapture dials a native audio host Unix socket, sends {"sample_rate": ...}\n,
// and waits for a bounded ready/error JSON handshake line before returning the PCM stream.
func StartSocketCapture(sockPath string, sampleRate int) (CaptureStream, error) {
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	if err := platform.ValidateSocketPath(sockPath); err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("unix", sockPath, 250*time.Millisecond)
	if err != nil {
		return nil, &platform.HostDialError{Err: err}
	}

	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))
	hdr, err := json.Marshal(map[string]int{"sample_rate": sampleRate})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Write(append(hdr, '\n')); err != nil {
		_ = conn.Close()
		return nil, err
	}

	// Keep the same bufio.Reader for subsequent PCM reads so any PCM bytes already
	// buffered after the handshake newline are never dropped.
	br := bufio.NewReader(conn)
	line, err := platform.ReadLineBounded(br, maxCaptureHandshakeBytes)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("audio host handshake failed: %w", err)
	}
	var hs captureHandshake
	if err := json.Unmarshal(line, &hs); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("invalid audio host handshake: %w", err)
	}
	if !hs.OK {
		_ = conn.Close()
		if hs.Error == "" {
			return nil, errors.New("audio host refused capture")
		}
		return nil, errors.New(hs.Error)
	}
	_ = conn.SetDeadline(time.Time{})
	return &sockStream{conn: conn, r: br}, nil
}
