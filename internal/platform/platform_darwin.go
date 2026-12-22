//go:build darwin

package platform

import (
	"context"
	"fmt"
	"net"
	"os/exec"
)

// Destination is an opaque, one-use reference to the native window sampled at Stop.
type Destination struct {
	socket string
	token  string
}

func CurrentDestination(ctx context.Context) (Destination, error) {
	sock, err := hostSockPath()
	if err != nil {
		return Destination{}, fmt.Errorf("could not locate the Cantrip.app host socket for the Stop destination: %w", err)
	}
	token, err := captureHostDestination(ctx, sock)
	if err != nil {
		return Destination{}, fmt.Errorf("could not capture the Stop destination from the matching Cantrip.app: %w", err)
	}
	return Destination{socket: sock, token: token}, nil
}

func (d Destination) Paste(text string) (<-chan error, error) {
	return sendHostPaste(d.socket, d.token, text)
}

// CurrentTarget asks the native macOS Cantrip.app host for the active display and
// focused window frame via its Unix control socket, falling back to full-screen.
func CurrentTarget(glowTarget string) Target {
	fallback := Target{Monitor: "main", Rect: nil, Radius: 12}
	sock, err := hostSockPath()
	if err != nil {
		return fallback
	}
	t, err := QueryHostTarget(sock, glowTarget)
	if err != nil {
		return fallback
	}
	return t
}

// SyncBinding notifies the native macOS host to re-register the global hotkey and
// checks the host's structured ack. An absent host returns (false, nil); a live
// host rejecting the hotkey returns an error.
func SyncBinding(_ string, hotkey, _ string, reload bool) (bool, error) {
	if !reload {
		return false, nil
	}
	sock, err := hostSockPath()
	if err != nil {
		return false, err
	}
	if err := SyncHostHotkey(sock, hotkey); err != nil {
		if IsHostAbsentErr(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func SyncBindingInStateDir(_ string, hyprLuaPath, hotkey, cliBin string, reload bool) (bool, error) {
	return SyncBinding(hyprLuaPath, hotkey, cliBin, reload)
}

func notificationCommand(ctx context.Context, title, body string) *exec.Cmd {
	script := `on run argv
		display notification (item 2 of argv) with title (item 1 of argv)
	end run`
	return exec.CommandContext(ctx, "osascript", "-e", script, title, body)
}

func DefaultASRPrefer() string {
	return "local"
}

func VerifyLoopbackPeerOwner(net.Addr, net.Addr) error {
	return nil
}
