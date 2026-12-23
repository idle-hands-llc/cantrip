package platform

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// MaxHostFrameBytes matches the Swift host control socket line limit (256 KiB).
const (
	MaxHostFrameBytes = 256 * 1024
	maxAckLineBytes   = 8 * 1024
)

var ErrFrameTooLarge = errors.New("host control request exceeds maximum frame size")

// HostDialError wraps errors returned by dialing a local host Unix socket so callers
// can distinguish host absence (ENOENT/ECONNREFUSED from dial) from path validation errors.
type HostDialError struct {
	Err error
}

func (e *HostDialError) Error() string { return e.Err.Error() }
func (e *HostDialError) Unwrap() error { return e.Err }

var dialUnixFn = func(sockPath string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", sockPath, timeout)
}

type hostAck struct {
	OK             *bool  `json:"ok"`
	Error          string `json:"error"`
	Destination    string `json:"destination"`
	RestorePending bool   `json:"restore_pending"`
	Skipped        bool   `json:"skipped"`
}

// ReadLineBounded reads a single `\n`-terminated line up to maxBytes (inclusive of `\n`) from br.
func ReadLineBounded(br *bufio.Reader, maxBytes int) ([]byte, error) {
	var line []byte
	for {
		frag, err := br.ReadSlice('\n')
		line = append(line, frag...)
		if len(line) > maxBytes {
			return nil, fmt.Errorf("response line exceeds %d bytes", maxBytes)
		}
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
}

func hostSockPath() (string, error) {
	return RuntimeSocketPath("CANTRIP_HOST_SOCK", "cantrip-host.sock")
}

func dialHost(sockPath string, timeout time.Duration) (net.Conn, error) {
	if err := ValidateSocketPath(sockPath); err != nil {
		return nil, err
	}
	conn, err := dialUnixFn(sockPath, timeout)
	if err != nil {
		return nil, &HostDialError{Err: err}
	}
	return conn, nil
}

// QueryHostTarget asks a local native host socket for the active display/window bounds.
func QueryHostTarget(sockPath, glowTarget string) (Target, error) {
	conn, err := dialHost(sockPath, 150*time.Millisecond)
	if err != nil {
		return Target{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(250 * time.Millisecond))

	req, err := json.Marshal(map[string]string{
		"action": "target",
		"mode":   glowTarget,
	})
	if err != nil {
		return Target{}, err
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return Target{}, err
	}
	line, err := ReadLineBounded(bufio.NewReader(conn), maxAckLineBytes)
	if err != nil {
		return Target{}, err
	}
	var t Target
	if err := json.Unmarshal(line, &t); err != nil {
		return Target{}, err
	}
	if t.Monitor == "" {
		t.Monitor = "main"
	}
	return t, nil
}

// SyncHostHotkey notifies a local native host socket to re-register the global hotkey
// and waits for a structured JSON ack so errors are never silently dropped.
func SyncHostHotkey(sockPath, hotkey string) error {
	conn, err := dialHost(sockPath, 150*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(400 * time.Millisecond))

	req, err := json.Marshal(map[string]string{
		"action": "hotkey",
		"hotkey": strings.TrimSpace(hotkey),
	})
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return err
	}
	ack, err := readHostAck(bufio.NewReader(conn))
	if err != nil {
		return fmt.Errorf("reading host hotkey ack: %w", err)
	}
	if !*ack.OK {
		return hostAckError(ack, "host rejected hotkey update")
	}
	return nil
}

func captureHostDestination(ctx context.Context, sockPath string) (string, error) {
	if err := ValidateSocketPath(sockPath); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	dialer := net.Dialer{Timeout: 150 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return "", &HostDialError{Err: err}
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if _, err := io.WriteString(conn, `{"action":"capture_destination"}`+"\n"); err != nil {
		return "", err
	}
	ack, err := readHostAck(bufio.NewReader(conn))
	if err != nil {
		return "", err
	}
	if !*ack.OK {
		return "", hostAckError(ack, "host could not identify the focused window")
	}
	if ack.Destination == "" {
		return "", errors.New("host did not return a Stop destination")
	}
	return ack.Destination, nil
}

// sendHostPaste issues exactly one request. An ambiguous dispatch ack is not proof
// that keys were not sent; never retry it. The returned restoration channel, when
// non-nil, sends nil for success, sends an error for failed or unconfirmed restore,
// or closes without a value if restoration was skipped to preserve a newer copy.
func sendHostPaste(sockPath, destination, text string) (<-chan error, error) {
	if destination == "" {
		return nil, errors.New("unknown Stop destination")
	}
	// Give the host the same dispatch cutoff so a stalled snapshot cannot paste late.
	// It must outlast the host's clipboard restoration for a dictation just before this one.
	deadline := time.Now().Add(3 * time.Second)
	req, err := json.Marshal(map[string]string{
		"action":               "paste_guarded",
		"destination":          destination,
		"text":                 text,
		"dispatch_deadline_ms": strconv.FormatInt(deadline.UnixMilli(), 10),
	})
	if err != nil {
		return nil, err
	}
	frame := append(req, '\n')
	if len(frame) > MaxHostFrameBytes {
		return nil, ErrFrameTooLarge
	}
	conn, err := dialHost(sockPath, 120*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return nil, err
	}
	if _, err := conn.Write(frame); err != nil {
		conn.Close()
		return nil, fmt.Errorf("writing paste request; check for insertion before copying: %w", err)
	}
	reader := bufio.NewReader(conn)
	ack, err := readHostAck(reader)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("paste dispatch unconfirmed; check for insertion before copying: %w", err)
	}
	if !*ack.OK {
		err = hostAckError(ack, "host paste failed")
	}
	if !ack.RestorePending {
		conn.Close()
		return nil, err
	}

	restored := make(chan error, 1)
	go func() {
		defer conn.Close()
		defer close(restored)
		if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			restored <- err
			return
		}
		ack, err := readHostAck(reader)
		switch {
		case err != nil:
			restored <- fmt.Errorf("restoration unconfirmed: %w", err)
		case !*ack.OK:
			restored <- hostAckError(ack, "host clipboard restore failed")
		case !ack.Skipped:
			restored <- nil
		}
	}()
	return restored, err
}

func readHostAck(reader *bufio.Reader) (hostAck, error) {
	line, err := ReadLineBounded(reader, maxAckLineBytes)
	if err != nil {
		return hostAck{}, err
	}
	var ack hostAck
	if err := json.Unmarshal(line, &ack); err != nil || ack.OK == nil {
		return hostAck{}, errors.New("invalid host acknowledgement")
	}
	return ack, nil
}

func hostAckError(ack hostAck, fallback string) error {
	if ack.Error != "" {
		return errors.New(ack.Error)
	}
	return errors.New(fallback)
}
