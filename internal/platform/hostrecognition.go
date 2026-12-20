package platform

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

// Recognition shares the host control frame cap but not the paste acknowledgement cap.
const (
	maxRecognitionAudioBytes  = 64 << 20
	maxRecognitionResultBytes = 1 << 20
)

var (
	ErrHostRecognitionUnavailable = errors.New("host recognition unavailable")
	ErrHostRecognitionAudioSize   = errors.New("recognition WAV must be between 1 byte and 64 MiB")
)

type HostRecognitionReply struct {
	State string  `json:"state"`
	Text  *string `json:"text"`
}

func CheckHostRecognition(ctx context.Context, model string, timeout time.Duration) (HostRecognitionReply, error) {
	return requestHostRecognition(ctx, "asr_health", model, nil, timeout)
}

func TranscribeHost(ctx context.Context, model string, wav []byte, timeout time.Duration) (HostRecognitionReply, error) {
	return requestHostRecognition(ctx, "asr_transcribe", model, wav, timeout)
}

func requestHostRecognition(ctx context.Context, action, model string, wav []byte, timeout time.Duration) (HostRecognitionReply, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return HostRecognitionReply{}, err
	}
	deadline, _ := ctx.Deadline()
	req := map[string]string{
		"action": action,
		"model":  model,
		// Round up so native wall-clock expiry cannot cut short Go's deadline.
		"deadline_ms": strconv.FormatInt(deadline.Add(time.Millisecond-time.Nanosecond).UnixMilli(), 10),
	}
	if action == "asr_transcribe" {
		if len(wav) == 0 || len(wav) > maxRecognitionAudioBytes {
			return HostRecognitionReply{}, ErrHostRecognitionAudioSize
		}
		req["wav_bytes"] = strconv.Itoa(len(wav))
	}
	frame, err := json.Marshal(req)
	if err != nil {
		return HostRecognitionReply{}, err
	}
	frame = append(frame, '\n')
	if len(frame) > MaxHostFrameBytes {
		return HostRecognitionReply{}, ErrFrameTooLarge
	}

	path, err := hostSockPath()
	if err == nil {
		err = ValidateSocketPath(path)
	}
	if err != nil {
		return HostRecognitionReply{}, fmt.Errorf("%w: %v", ErrHostRecognitionUnavailable, err)
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		if ctx.Err() != nil {
			return HostRecognitionReply{}, ctx.Err()
		}
		return HostRecognitionReply{}, fmt.Errorf("%w: %v", ErrHostRecognitionUnavailable, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return HostRecognitionReply{}, err
	}

	var reply HostRecognitionReply
	buffers := net.Buffers{frame, wav}
	if _, err = buffers.WriteTo(conn); err == nil {
		var line []byte
		line, err = ReadLineBounded(bufio.NewReader(conn), maxRecognitionResultBytes)
		if err == nil {
			parseErr := json.Unmarshal(line, &reply)
			hasState, hasText := reply.State != "", reply.Text != nil
			if parseErr != nil || hasState == hasText {
				err = errors.New("invalid host recognition response")
			}
		}
	}
	if ctx.Err() != nil {
		return HostRecognitionReply{}, ctx.Err()
	}
	if !time.Now().Before(deadline) {
		return HostRecognitionReply{}, context.DeadlineExceeded
	}
	if err != nil {
		return HostRecognitionReply{}, err
	}
	return reply, nil
}
