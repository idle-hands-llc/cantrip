package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/daemon"
)

func TestDaemonStartupReportsHotkeyRejectedByMacApp(t *testing.T) {
	dir := shortPrivateTempDir(t)
	sock, host := filepath.Join(dir, "d.sock"), filepath.Join(dir, "host.sock")
	startFakeDaemon(t, host, `{"ok":false,"error":"hotkey rejected"}`)
	env := []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir, "XDG_STATE_HOME=" + dir,
		"CANTRIP_SOCK=" + sock, "CANTRIP_HOST_SOCK=" + host}
	startTestDaemon(t, buildTestBin(t), sock, env, "status")
	res, err := daemon.SendCommand(sock, "status")
	if err != nil || res.State == nil || !strings.Contains(res.State.LastError, "not active: ") ||
		!strings.Contains(res.State.LastError, "hotkey rejected") {
		t.Fatalf("startup did not report the rejected hotkey: %+v, %v", res.State, err)
	}
}
