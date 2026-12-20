package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var testBin struct {
	once      sync.Once
	dir, path string
	err       error
}

func buildTestBin(t *testing.T) string {
	t.Helper()
	testBin.once.Do(func() {
		testBin.dir, testBin.err = os.MkdirTemp("", "cantrip-test-bin-")
		if testBin.err != nil {
			return
		}
		testBin.path = filepath.Join(testBin.dir, "cantrip")
		build := exec.Command("go", "build", "-trimpath", "-o", testBin.path, ".")
		if out, err := build.CombinedOutput(); err != nil {
			testBin.err = fmt.Errorf("go build: %w\n%s", err, out)
		}
	})
	if testBin.err != nil {
		t.Fatal(testBin.err)
	}
	return testBin.path
}

func shortPrivateTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mm")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestConfigSetDoesNotEchoSecrets(t *testing.T) {
	binPath := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	cfgPath := filepath.Join(dir, "config.toml")
	emptyPathDir := filepath.Join(dir, "bin")
	if err := os.Mkdir(emptyPathDir, 0o700); err != nil {
		t.Fatal(err)
	}

	sentinel := "sk-sentinel-do-not-print-9911"
	cmd := exec.Command(binPath, "config", "set", "asr.remote_api_key", sentinel)
	// Fully isolate PATH, short 0700 runtime dir, and host/daemon sockets so the test
	// works on Linux and Darwin without touching any live compositor or host daemon.
	cmd.Env = []string{
		"HOME=" + dir,
		"PATH=" + emptyPathDir,
		"XDG_RUNTIME_DIR=" + dir,
		"CANTRIP_CONFIG=" + cfgPath,
		"CANTRIP_SOCK=" + filepath.Join(dir, "d.sock"),
		"CANTRIP_HOST_SOCK=" + filepath.Join(dir, "h.sock"),
		"CANTRIP_HYPR_LUA=" + filepath.Join(dir, "hypr.lua"),
		"HYPRLAND_INSTANCE_SIGNATURE=",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("config set failed: %v\n%s", err, string(out))
	}
	if strings.Contains(string(out), sentinel) {
		t.Fatalf("secret value leaked in CLI output: %q", string(out))
	}
}

func TestPathsCommandOutputsExpectedPaths(t *testing.T) {
	binPath := buildTestBin(t)
	goodDir := shortPrivateTempDir(t)

	// A shell invocation and a daemon launched by Finder can have different
	// environments without changing the legacy config path or touching either root.
	xdg := filepath.Join(goodDir, "xdg")
	override := filepath.Join(goodDir, "shell-only")
	if err := os.Symlink(filepath.Join(goodDir, "missing"), override); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		env        []string
		src, cache string
	}{
		{"home defaults", nil, filepath.Join(goodDir, ".config/cantrip/themes"), filepath.Join(goodDir, ".cache/cantrip/themes")},
		{"daemon XDG", []string{"XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + xdg + "/cache"}, filepath.Join(xdg, "cantrip/themes"), filepath.Join(xdg, "cache/cantrip/themes")},
		{"shell override", []string{"CANTRIP_THEMES_DIR=" + override}, override, filepath.Join(goodDir, ".cache/cantrip/themes")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(binPath, "paths", "--json")
			cmd.Env = append([]string{"HOME=" + goodDir, "XDG_RUNTIME_DIR=" + goodDir}, tc.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("paths --json: %v\n%s", err, out)
			}
			var got map[string]string
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("invalid JSON from paths: %v\n%s", err, out)
			}
			if got["runtime_dir"] != goodDir || got["overlay_sock"] != filepath.Join(goodDir, "cantrip-overlay.sock") ||
				got["config_path"] != filepath.Join(goodDir, ".config/cantrip/config.toml") ||
				got["themes_dir"] != tc.src || got["themes_cache_dir"] != tc.cache ||
				got["themes_cache_id"] != fmt.Sprintf("%x", sha256.Sum256([]byte(tc.cache))) {
				t.Fatalf("unexpected paths output: %+v", got)
			}
		})
	}
}

func TestStatusRequiresListeningOverlaySocket(t *testing.T) {
	binPath := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "overlay.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ln.SetUnlinkOnClose(false)

	check := func(path string, want bool) {
		t.Helper()
		cmd := exec.Command(binPath, "status", "--json", "--no-health")
		cmd.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_OVERLAY_SOCK=" + path}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("status --json --no-health failed: %v\n%s", err, out)
		}
		var got struct {
			OverlayRunning bool `json:"overlay_running"`
		}
		if err := json.Unmarshal(out, &got); err != nil || got.OverlayRunning != want {
			t.Fatalf("overlay_running for %s; want %v: %v\n%s", path, want, err, out)
		}
	}
	check(dir+"/sub/../overlay.sock", false)
	check(path, true)
	if err := ln.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var probe [1]byte
	if n, err := conn.Read(probe[:]); n != 0 || err != io.EOF {
		t.Fatalf("overlay probe sent data or left socket open: %d, %v", n, err)
	}

	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("fixture did not leave stale socket: %v", err)
	}
	check(path, false)
}
