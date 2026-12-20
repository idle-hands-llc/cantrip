//go:build linux || darwin

package audio

import (
	"io"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// execStream wraps a subprocess writing raw mono s16le PCM to stdout.
type execStream struct {
	cmd      *exec.Cmd
	stdout   io.ReadCloser
	waitOnce sync.Once
	waitDone chan struct{}
}

func startExecStream(cmd *exec.Cmd) (CaptureStream, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execStream{
		cmd:      cmd,
		stdout:   stdout,
		waitDone: make(chan struct{}),
	}, nil
}

func (s *execStream) Read(p []byte) (int, error) {
	return s.stdout.Read(p)
}

func (s *execStream) Stop() {
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	go func() {
		select {
		case <-s.waitDone:
		case <-time.After(1 * time.Second):
			_ = s.cmd.Process.Kill()
		}
	}()
}

func (s *execStream) Close() error {
	_ = s.stdout.Close()
	s.waitOnce.Do(func() {
		_ = s.cmd.Wait()
		close(s.waitDone)
	})
	return nil
}
