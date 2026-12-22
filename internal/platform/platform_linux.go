//go:build linux

package platform

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/hypr"
)

type Destination = hypr.Destination

func CurrentDestination(ctx context.Context) (Destination, error) {
	return hypr.CurrentDestination(ctx)
}

func CurrentTarget(glowTarget string) Target {
	t := hypr.CurrentTarget(glowTarget)
	return Target{
		Monitor: t.Monitor,
		Rect:    t.Rect,
		Radius:  t.Radius,
	}
}

// BindingStateDir is wired once by the Linux CLI at startup. The daemon
// supplies its state directory directly; platform cannot import config.
var BindingStateDir func() string

func SyncBinding(hyprLuaPath, hotkey, cliBin string, reload bool) (bool, error) {
	if BindingStateDir == nil {
		return false, fmt.Errorf("synchronize Hyprland hotkey: Cantrip state directory is unavailable")
	}
	return syncBindingInStateDir(BindingStateDir(), hyprLuaPath, hotkey, cliBin, reload, true)
}

func SyncBindingInStateDir(stateDir, hyprLuaPath, hotkey, cliBin string, reload bool) (bool, error) {
	return syncBindingInStateDir(stateDir, hyprLuaPath, hotkey, cliBin, reload, false)
}

func syncBindingInStateDir(stateDir, hyprLuaPath, hotkey, cliBin string, reload, allowDeferred bool) (bool, error) {
	if !filepath.IsAbs(stateDir) || filepath.Clean(stateDir) != stateDir {
		return false, fmt.Errorf("synchronize Hyprland hotkey: invalid Cantrip state directory %q", stateDir)
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	binding := hypr.ManagedLua{Path: hyprLuaPath, Owner: hypr.LuaOwner(stateDir), CLI: cliBin, LegacyCLI: exe}
	changed, err := binding.Sync(hotkey, reload)
	// A CLI save can defer activation; a daemon cannot report it synchronized.
	if err == nil && !allowDeferred && os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		var pending bool
		pending, err = binding.ReloadPending(hotkey)
		if err == nil && pending {
			err = fmt.Errorf("Hyprland binding reload is pending; retry in the active Hyprland session")
		}
	}
	if err != nil {
		return changed, fmt.Errorf("synchronize Hyprland hotkey: %w", err)
	}
	return changed, nil
}

func notificationCommand(ctx context.Context, title, body string) *exec.Cmd {
	return exec.CommandContext(ctx, "notify-send", "-a", "cantrip", title, body)
}

func DefaultASRPrefer() string {
	return "remote"
}

// VerifyLoopbackPeerOwner verifies that the server peer of an established loopback TCP
// connection is owned by the current effective uid or root (uid 0). Non-loopback peers
// are allowed without consulting /proc/net/tcp*.
func VerifyLoopbackPeerOwner(local, remote net.Addr) error {
	remoteAP, err := tcpAddrToNormalizedAddrPort(remote)
	if err != nil {
		return fmt.Errorf("cannot verify local ASR peer: %w", err)
	}
	if !remoteAP.Addr().IsLoopback() {
		return nil
	}
	localAP, err := tcpAddrToNormalizedAddrPort(local)
	if err != nil {
		return fmt.Errorf("cannot verify local ASR peer on port %d: %w", remoteAP.Port(), err)
	}
	readTables := func() (string, string, error) {
		tcpBytes, err := os.ReadFile("/proc/net/tcp")
		if err != nil {
			return "", "", fmt.Errorf("cannot verify local ASR peer on port %d: %w", remoteAP.Port(), err)
		}
		var tcp6Text string
		tcp6Bytes, err := os.ReadFile("/proc/net/tcp6")
		if err != nil {
			_, ipv6SysErr := os.Stat("/proc/sys/net/ipv6")
			if !allowMissingTCP6(err, ipv6SysErr) {
				return "", "", fmt.Errorf("cannot verify local ASR peer on port %d: %w", remoteAP.Port(), err)
			}
		} else {
			tcp6Text = string(tcp6Bytes)
		}
		return string(tcpBytes), tcp6Text, nil
	}
	return verifyPeerSocketOwnerWithRetry(readTables, localAP, remoteAP, os.Geteuid(), time.Second, 10*time.Millisecond)
}
