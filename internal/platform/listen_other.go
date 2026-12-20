//go:build !linux && !darwin

package platform

import (
	"errors"
	"io"
	"net"
	"os"
)

type noopCloser struct{}

func (noopCloser) Close() error { return nil }

func AcquireDaemonLock(string) (io.Closer, error) {
	return noopCloser{}, nil
}

func ListenUnixSecure(sockPath string) (net.Listener, error) {
	return net.Listen("unix", sockPath)
}

func ValidatedRuntimeDir() (string, error) {
	return RuntimeDir(), nil
}

func IsHostAbsentErr(err error) bool {
	var dialErr *HostDialError
	if !errors.As(err, &dialErr) {
		return false
	}
	return errors.Is(dialErr.Err, os.ErrNotExist)
}
