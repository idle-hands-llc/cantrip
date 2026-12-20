package main

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/setup"
)

func TestMacSetupRemoveAndRestart(t *testing.T) {
	home := shortPrivateTempDir(t)
	app := filepath.Join(home, "Cantrip.app", "Contents", "MacOS")
	cli := filepath.Join(app, "cantrip")
	bin, err := os.ReadFile(buildTestBin(t))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, cli, string(bin), 0o755)
	writeFile(t, filepath.Join(app, "CantripApp"), `#!/bin/sh
printf '%s\n' "$@" >> "$HOME/host-calls"
`, 0o755)
	sock := filepath.Join(home, "daemon.sock")
	env := []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + home, "CANTRIP_SOCK=" + sock}
	prepareTestSetup(t, cli, env)
	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command(cli, args...)
		cmd.Env = env
		return cmd.CombinedOutput()
	}

	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req map[string]string
		if json.NewDecoder(conn).Decode(&req) == nil && req["command"] == "status" {
			_, _ = conn.Write([]byte(`{"ok":true,"state":{"phase":"transcribing"}}` + "\n"))
		}
	}()
	if out, err := run("restart"); err == nil || !bytes.Contains(out, []byte("transcribing")) {
		t.Fatalf("restart must refuse live dictation: %v, %s", err, out)
	}
	calls := filepath.Join(home, "host-calls")
	assertMissing(t, calls)

	for _, path := range []string{".local/state/cantrip/failed/keep.wav", "Library/Application Support/FluidAudio/Models/keep.bin"} {
		writeFile(t, filepath.Join(home, path), "keep", 0o600)
	}
	if out, err := run("setup", "--remove"); err != nil {
		t.Fatalf("remove: %v, %s", err, out)
	}
	if data, err := os.ReadFile(calls); err != nil || string(data) != "--remove-setup\n" {
		t.Fatalf("remove did not ask its bundled host to unregister and quit: %v, %s", err, data)
	}
	out, err := run("setup", "--status", "--json")
	var status setup.Status
	if err != nil || json.Unmarshal(out, &status) != nil || status.Kind != setup.NotStarted {
		t.Fatalf("remove left setup state: %v, %s", err, out)
	}
	for _, path := range []string{".config/cantrip/config.toml", ".local/state/cantrip/failed/keep.wav", "Library/Application Support/FluidAudio/Models/keep.bin"} {
		if _, err := os.Stat(filepath.Join(home, path)); err != nil {
			t.Fatal(err)
		}
	}
	assertMissing(t, filepath.Join(home, ".local/bin/cantrip"))
}
