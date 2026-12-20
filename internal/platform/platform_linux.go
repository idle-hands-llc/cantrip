//go:build linux

package platform

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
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

func SyncBinding(hyprLuaPath, hotkey, cliBin string, reload bool) (bool, error) {
	return hypr.SyncBinding(hyprLuaPath, hotkey, cliBin, reload)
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
