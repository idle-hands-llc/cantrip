//go:build !linux && !darwin

package platform

import (
	"context"
	"net"
	"os"
	"os/exec"
)

type Destination struct{}

func CurrentDestination(context.Context) (Destination, error) { return Destination{}, nil }

func CurrentTarget(string) Target {
	return Target{Monitor: "main"}
}

func SyncBinding(string, string, string, bool) (bool, error) {
	return false, nil
}

func SyncBindingInStateDir(string, string, string, string, bool) (bool, error) {
	return false, nil
}

func notificationCommand(context.Context, string, string) *exec.Cmd { return nil }

func RuntimeDir() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return d
	}
	return os.TempDir()
}

func ValidateRuntimeDir(string) error { return nil }

func DefaultASRPrefer() string {
	return "remote"
}

func VerifyLoopbackPeerOwner(net.Addr, net.Addr) error {
	return nil
}
