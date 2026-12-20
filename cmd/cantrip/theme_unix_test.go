//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/daemon"
	"github.com/idle-hands-llc/cantrip/internal/overlay"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

func TestThemeAuthorCommands(t *testing.T) {
	bin := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sources := filepath.Join(dir, "source")
	sock := filepath.Join(dir, "d.sock")
	cfgPath := filepath.Join(dir, "config.toml")
	env := []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_SOCK=" + sock,
		"CANTRIP_CONFIG=" + cfgPath, "CANTRIP_THEMES_DIR=" + sources, "PATH=" + dir}
	run := func(args ...string) (string, string, error) {
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return string(out), stderr.String(), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, stderr, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, stderr)
		}
		return out
	}
	mustFail := func(phrase string, args ...string) {
		t.Helper()
		out, stderr, err := run(args...)
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || out != "" || !strings.Contains(stderr, phrase) {
			t.Fatalf("%v: expected %q on stderr and exit 1, got stdout=%q stderr=%q err=%v", args, phrase, out, stderr, err)
		}
	}
	if got := must("theme", "spec"); got != themes.Spec() {
		t.Fatal("theme spec differs from the embedded guide")
	}
	if _, err := os.Stat(sources); !os.IsNotExist(err) {
		t.Fatal("theme spec created the source directory")
	}
	if out := must("theme", "path"); strings.TrimSpace(out) != sources {
		t.Fatalf("theme path = %q", out)
	}
	guide := filepath.Join(sources, "README.md")
	data, err := os.ReadFile(guide)
	if err != nil || string(data) != themes.Spec() {
		t.Fatalf("guide differs from spec: %v", err)
	}
	if err := os.WriteFile(guide, []byte("author notes"), 0600); err != nil {
		t.Fatal(err)
	}
	must("theme", "new", "trace")
	must("theme", "fork", "horizon", "art")
	must("theme", "fork", "custom/art", "copy")
	mustFail("exists", "theme", "new", "trace")
	data, err = os.ReadFile(guide)
	if err != nil || string(data) != "author notes" {
		t.Fatalf("author notes overwritten: %v, %s", err, data)
	}
	var catalog themeCatalog
	if err := json.Unmarshal([]byte(must("theme", "list", "--json")), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.BuiltinStyles) != len(config.GlowStyles) || len(catalog.CustomStyles) != 3 {
		t.Fatalf("bad catalog: %+v", catalog)
	}
	for i, slug := range []string{"art", "copy", "trace"} {
		row := catalog.CustomStyles[i]
		if row.ID != "custom/"+slug || row.Status != "unchecked" || row.SourcePath != filepath.Join(sources, slug+".frag") {
			t.Errorf("bad catalog row: %+v", row)
		}
	}
	mustFail("theme dev", "demo", "--style", "custom/trace")

	mustFail("running daemon", "theme", "dev", "trace", "--sim", "--target", "monitor")
}

func TestThemeListPreservesBuiltinsWhenCustomDiscoveryFails(t *testing.T) {
	bin := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sources := filepath.Join(dir, "source")
	if err := os.Mkdir(sources, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sources, 0755); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "text"} {
		t.Run(format, func(t *testing.T) {
			args := []string{"theme", "list"}
			if format == "json" {
				args = append(args, "--json")
			}
			cmd := exec.Command(bin, args...)
			cmd.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_THEMES_DIR=" + sources}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || !strings.Contains(stderr.String(), "custom themes") || !strings.Contains(stderr.String(), sources) {
				t.Fatalf("expected a usable catalog and a discovery warning: %v, stdout=%s, stderr=%s", err, out, &stderr)
			}
			if format == "json" {
				var catalog themeCatalog
				if err := json.Unmarshal(out, &catalog); err != nil || len(catalog.BuiltinStyles) != len(config.GlowStyles) || catalog.CustomStyles == nil || len(catalog.CustomStyles) != 0 {
					t.Fatalf("unexpected catalog: %+v, %v", catalog, err)
				}
				for i, id := range config.GlowStyles {
					if catalog.BuiltinStyles[i].ID != id {
						t.Fatalf("builtin %d = %q, want %q", i, catalog.BuiltinStyles[i].ID, id)
					}
				}
				return
			}
			for _, id := range config.GlowStyles {
				if !bytes.Contains(out, []byte("  "+id+"\t")) {
					t.Errorf("text catalog missing built-in %q", id)
				}
			}
		})
	}
}

func TestThemeCommandsRefuseDaemonRootMismatch(t *testing.T) {
	bin := buildTestBin(t)
	for _, scenario := range []string{"shell-only source", "daemon-only source", "Finder cache"} {
		t.Run(scenario, func(t *testing.T) {
			dir := shortPrivateTempDir(t)
			sock := filepath.Join(dir, "d.sock")
			cfg := filepath.Join(dir, "config.toml")
			base := []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir,
				"CANTRIP_SOCK=" + sock, "CANTRIP_CONFIG=" + cfg, "CANTRIP_STATE_FILE=" + filepath.Join(dir, "state.json"),
				"CANTRIP_HOST_SOCK=" + filepath.Join(dir, "absent-host.sock")}
			daemonEnv, cliEnv := append([]string(nil), base...), append([]string(nil), base...)
			switch scenario {
			case "shell-only source":
				cliEnv = append(cliEnv, "CANTRIP_THEMES_DIR="+filepath.Join(dir, "shell"))
			case "daemon-only source":
				daemonEnv = append(daemonEnv, "CANTRIP_THEMES_DIR="+filepath.Join(dir, "daemon"))
			case "Finder cache":
				cliEnv = append(cliEnv, "XDG_CACHE_HOME="+filepath.Join(dir, "login-cache"))
				daemonEnv = append(daemonEnv, "XDG_CACHE_HOME="+filepath.Join(dir, "finder-cache"))
			}
			startTestDaemon(t, bin, sock, daemonEnv, "theme_roots")
			for _, args := range [][]string{
				{"theme", "dev", "trace", "--sim", "--target", "monitor"},
				{"config", "set", "glow_style", "custom/trace"},
			} {
				cmd := exec.Command(bin, args...)
				cmd.Env = cliEnv
				out, err := cmd.CombinedOutput()
				if err == nil || !bytes.Contains(out, []byte("incompatible theme roots")) {
					t.Fatalf("%v: did not reject mismatched roots: %v: %s", args, err, out)
				}
			}
			data, err := os.ReadFile(cfg)
			if err != nil || !bytes.Contains(data, []byte(`glow_style = "horizon"`)) {
				t.Fatalf("root mismatch changed the config: %v", err)
			}
		})
	}
}

func startTestDaemon(t *testing.T, bin, sock string, env []string, readinessRPC string) {
	t.Helper()
	prepareTestSetup(t, bin, env)
	proc := exec.Command(bin, "serve")
	proc.Env = env
	var stderr bytes.Buffer
	proc.Stderr = &stderr
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- proc.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = proc.Process.Kill()
		<-done
		if t.Failed() && stderr.Len() != 0 {
			t.Logf("fixture daemon stderr: %s", &stderr)
		}
	})
	// Cold executable scans can delay the first launch on macOS.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-done:
			t.Fatalf("fixture daemon exited before it was ready: %v", err)
		default:
		}
		if res, err := daemon.SendCommand(sock, readinessRPC); err == nil && res.OK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture daemon did not become ready")
		}
	}
}

func TestThemeDevCLIUsesFixtureOverlayUntilInterrupted(t *testing.T) {
	bin := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sock := filepath.Join(dir, "d.sock")
	overlayPath := filepath.Join(dir, "o.sock")
	ln, err := net.Listen("unix", overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	env := []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir,
		"CANTRIP_SOCK=" + sock, "CANTRIP_OVERLAY_SOCK=" + overlayPath, "CANTRIP_HOST_SOCK=" + filepath.Join(dir, "absent-host.sock")}
	startTestDaemon(t, bin, sock, env, "theme_roots")
	frames := make(chan overlay.Message, 8)
	idleFrames := make(chan overlay.Message, 1)
	overlayDone := make(chan struct{})
	defer close(overlayDone)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			dec := json.NewDecoder(conn)
			for {
				var frame overlay.Message
				if err := dec.Decode(&frame); err != nil {
					break
				}
				if frame.State == "idle" {
					select {
					case idleFrames <- frame:
					case <-overlayDone:
						_ = conn.Close()
						return
					}
				} else {
					select {
					case frames <- frame:
					default:
					}
				}
			}
			_ = conn.Close()
		}
	}()
	proc := exec.Command(bin, "theme", "dev", "uncreated", "--sim", "--target", "monitor")
	proc.Env = env
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer proc.Process.Kill()
	done := make(chan error, 1)
	go func() { done <- proc.Wait() }()
	waitFrame := func(ch <-chan overlay.Message, pred func(overlay.Message) bool) overlay.Message {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case frame := <-ch:
				if pred(frame) {
					return frame
				}
			case <-deadline:
				t.Fatal("fixture overlay did not receive the expected frame")
				return overlay.Message{}
			}
		}
	}
	preview := waitFrame(frames, func(frame overlay.Message) bool { return frame.Preview == "dev" && len(frame.Wave) == 32 })
	// The connection must outlive the normal command deadline, even when the
	// author has not yet created a shader and the daemon displays horizon.
	deadline := time.After(4200 * time.Millisecond)
waiting:
	for {
		select {
		case err := <-done:
			t.Fatalf("dev quit before interrupt: %v", err)
		case <-frames:
		case <-deadline:
			break waiting
		}
	}
	res, err := daemon.SendCommand(sock, "status")
	if err != nil || res.State == nil || res.State.PreviewMode != "synthetic" || res.State.Session != preview.Session {
		t.Fatalf("lease did not outlive one-shot deadline: %+v: %v", res, err)
	}
	if err := proc.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("interrupted dev: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("dev did not exit after interrupt")
	}
	waitFrame(idleFrames, func(frame overlay.Message) bool {
		return frame.Instant && frame.Session == preview.Session
	})
}

func TestThemeDevCLIReportsLiveCaptureEOF(t *testing.T) {
	bin := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sock := filepath.Join(dir, "d.sock")
	overlayPath := filepath.Join(dir, "o.sock")
	ln, err := net.Listen("unix", overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	capture := "parec"
	if runtime.GOOS == "darwin" {
		capture = "rec"
	}
	if err := os.WriteFile(filepath.Join(dir, capture), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir,
		"CANTRIP_SOCK=" + sock, "CANTRIP_OVERLAY_SOCK=" + overlayPath,
		"CANTRIP_HOST_SOCK=" + filepath.Join(dir, "absent-host.sock"), "CANTRIP_AUDIO_SOCK=" + filepath.Join(dir, "absent-audio.sock")}
	startTestDaemon(t, bin, sock, env, "theme_roots")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	proc := exec.CommandContext(ctx, bin, "theme", "dev", "trace")
	proc.Env = env
	var stderr bytes.Buffer
	proc.Stderr = &stderr
	var exit *exec.ExitError
	if err := proc.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(stderr.String(), "audio capture ended") || !strings.Contains(stderr.String(), "EOF") {
		t.Fatalf("expected a live capture failure on stderr and exit 1, got %v: %s", err, &stderr)
	}
	if res, err := daemon.SendCommand(sock, "status"); err != nil || !res.OK || res.Phase != "idle" {
		t.Fatalf("failed preview still active: %+v, %v", res, err)
	}
}

func TestThemeCheckAndOfflineSelection(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux executable compiler override fixture")
	}
	bin := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	tool := filepath.Join(dir, "qsb")
	body := `#!/bin/sh
while [ "$1" != -o ]; do shift; done
shift
printf compiled > "$1"
`
	if err := os.WriteFile(tool, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	sources := filepath.Join(dir, "source")
	cache := filepath.Join(dir, "cache", "cantrip", "themes")
	cfg := filepath.Join(dir, "config.toml")
	env := []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir, "XDG_CACHE_HOME=" + filepath.Join(dir, "cache"),
		"CANTRIP_CONFIG=" + cfg, "CANTRIP_THEMES_DIR=" + sources, "CANTRIP_QSB=" + tool}
	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		return cmd.CombinedOutput()
	}
	if out, err := run("theme", "new", "trace"); err != nil {
		t.Fatalf("new: %v: %s", err, out)
	}
	for _, input := range []string{"trace", "custom/trace", filepath.Join(sources, "trace.frag")} {
		if out, err := run("theme", "check", input); err != nil {
			t.Fatalf("check %s: %v: %s", input, err, out)
		}
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatal("check populated the selection cache")
	}
	if out, err := run("config", "set", "glow_style", "custom/trace"); err != nil || !bytes.Contains(out, []byte("Configured")) {
		t.Fatalf("offline selection: %v: %s", err, out)
	}
	before, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := run("config", "set", "glow_style", "custom/missing"); err == nil || !bytes.Contains(out, []byte("theme check custom/missing")) {
		t.Fatalf("failed selection: %v: %s", err, out)
	}
	after, err := os.ReadFile(cfg)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("failed selection changed config: %v", err)
	}
}
