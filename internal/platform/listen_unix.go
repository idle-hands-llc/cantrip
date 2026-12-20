//go:build linux || darwin

package platform

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type flockCloser struct {
	file *os.File
}

func (f *flockCloser) Close() error {
	if f.file == nil {
		return nil
	}
	_ = syscall.Flock(int(f.file.Fd()), syscall.LOCK_UN)
	err := f.file.Close()
	f.file = nil
	return err
}

// AcquireDaemonLock validates the parent runtime directory and takes a non-blocking exclusive
// flock next to sockPath so a second daemon cannot displace a live instance or overwrite its state.
func AcquireDaemonLock(sockPath string) (io.Closer, error) {
	dir := filepath.Dir(sockPath)
	if err := ValidateRuntimeDir(dir); err != nil {
		return nil, fmt.Errorf("unsafe runtime directory for %s: %w", sockPath, err)
	}
	lockPath := sockPath + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open daemon lock %s: %w", lockPath, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("cantrip daemon is already running (lock held: %s)", lockPath)
		}
		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	return &flockCloser{file: f}, nil
}

// ListenUnixSecure binds a Unix domain socket at sockPath safely:
//   - Validates the parent directory ownership and permissions (0700).
//   - Only unlinks an existing entry if lstat confirms it is a Unix socket (S_IFSOCK)
//     AND a connect probe fails specifically with ECONNREFUSED.
//   - Creates the socket under a 0077 umask and chmods it to 0600.
func ListenUnixSecure(sockPath string) (net.Listener, error) {
	if err := ValidateRuntimeDir(filepath.Dir(sockPath)); err != nil {
		return nil, fmt.Errorf("unsafe runtime directory for %s: %w", sockPath, err)
	}

	if info, err := os.Lstat(sockPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("refusing to unlink non-socket path %s (mode %v)", sockPath, info.Mode())
		}
		probe, dialErr := net.DialTimeout("unix", sockPath, 150*time.Millisecond)
		if dialErr == nil {
			_ = probe.Close()
			return nil, fmt.Errorf("cantrip daemon is already running on %s", sockPath)
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("refusing to unlink socket %s (probe failed with %v, not ECONNREFUSED)", sockPath, dialErr)
		}
		if rmErr := os.Remove(sockPath); rmErr != nil {
			return nil, fmt.Errorf("remove stale socket %s: %w", sockPath, rmErr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("lstat %s: %w", sockPath, err)
	}

	oldMask := syscall.Umask(0o077)
	ln, err := net.Listen("unix", sockPath)
	syscall.Umask(oldMask)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(sockPath, 0o600)
	return ln, nil
}

// IsHostAbsentErr reports whether err is a Unix socket dial error indicating no local host is listening.
// Validation or filesystem errors outside dial never match.
func IsHostAbsentErr(err error) bool {
	var dialErr *HostDialError
	if !errors.As(err, &dialErr) {
		return false
	}
	return errors.Is(dialErr.Err, os.ErrNotExist) || errors.Is(dialErr.Err, syscall.ECONNREFUSED)
}
