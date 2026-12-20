//go:build linux || darwin

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ValidateRuntimeDir ensures dir exists as a real (non-symlink) directory owned by the
// current user with no group/other permissions (mode 0700). Never chmods a pre-existing
// path; fails closed on unsafe or symlinked directories.
func ValidateRuntimeDir(dir string) error {
	if dir == "" {
		return errors.New("runtime directory path is empty")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat runtime dir %q: %w", dir, err)
		}
		if err := createPrivateDir(dir); err != nil {
			return err
		}
		info, err = os.Lstat(dir)
		if err != nil {
			return fmt.Errorf("stat created runtime dir %q: %w", dir, err)
		}
	}

	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("runtime dir %q must not be a symlink", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("runtime dir %q is not a directory", dir)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("runtime dir %q: unable to inspect owner", dir)
	}
	if int(st.Uid) != os.Getuid() {
		return fmt.Errorf("runtime dir %q owned by uid %d, expected %d", dir, st.Uid, os.Getuid())
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("runtime dir %q has unsafe permissions %04o (group/other access not allowed)", dir, perm)
	}
	return nil
}

// createPrivateDir creates dir (and any missing parents) with mode 0700 without touching
// permissions on pre-existing paths or mutating the process-wide umask.
func createPrivateDir(dir string) error {
	parent := filepath.Dir(dir)
	if parent != "" && parent != dir {
		if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(parent, 0o700); err != nil {
				return fmt.Errorf("create parent for runtime dir %q: %w", dir, err)
			}
		}
	}
	err := os.Mkdir(dir, 0o700)
	if err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create runtime dir %q: %w", dir, err)
	}
	return nil
}

func runtimeDirPath() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("cantrip-%d", os.Getuid()))
}

// RuntimeDir returns the selected path even if it cannot be created or validated.
func RuntimeDir() string {
	dir := runtimeDirPath()
	_ = ValidateRuntimeDir(dir)
	return dir
}

// ValidatedRuntimeDir resolves and validates the per-user runtime directory, failing closed
// if XDG_RUNTIME_DIR or the fallback directory is unsafe.
func ValidatedRuntimeDir() (string, error) {
	dir := runtimeDirPath()
	if err := ValidateRuntimeDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}
