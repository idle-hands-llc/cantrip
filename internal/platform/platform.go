package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// Target describes the focused display/window region for the soundwave overlay.
type Target struct {
	Monitor string    `json:"monitor"`
	Rect    []float64 `json:"rect"`
	Radius  float64   `json:"radius"`
}

const DefaultLocalASREndpoint = "http://127.0.0.1:8786/v1/audio/transcriptions"

func DefaultHotkey() string {
	return "CTRL + SPACE"
}

func Notify(title, body string) {
	if cmd := notificationCommand(context.Background(), title, body); cmd != nil && cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

// NotifyAndWait lets short-lived commands wait for the desktop notification helper.
func NotifyAndWait(ctx context.Context, title, body string) {
	if cmd := notificationCommand(ctx, title, body); cmd != nil {
		_ = cmd.Run()
	}
}

// IsBundledLocalASR identifies the compatibility URL for the Mac app's local route.
// The same URL remains an HTTP endpoint on Linux and when explicitly used as a remote route.
func IsBundledLocalASR(localEndpoint string) bool {
	return runtime.GOOS == "darwin" && localEndpoint == DefaultLocalASREndpoint
}

// RuntimeSocketPath uses the environment override after validating its parent directory,
// or joins the validated runtime directory with the default socket name.
func RuntimeSocketPath(overrideEnv, socketName string) (string, error) {
	if p := os.Getenv(overrideEnv); p != "" {
		if err := ValidateRuntimeDir(filepath.Dir(p)); err != nil {
			return "", err
		}
		return p, nil
	}
	dir, err := ValidatedRuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, socketName), nil
}

// ValidateSocketPath rejects empty or non-clean paths (e.g. `..` traversal after a symlink)
// on all platforms, and validates that the parent directory is private on supported OSes.
func ValidateSocketPath(p string) error {
	if p == "" {
		return errors.New("socket path is empty")
	}
	if filepath.Clean(p) != p {
		return fmt.Errorf("socket path %q must be clean (no '..' or redundant separators)", p)
	}
	return ValidateRuntimeDir(filepath.Dir(p))
}
