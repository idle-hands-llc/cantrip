//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/idle-hands-llc/cantrip/internal/setup"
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
	must("theme", "list", "--json")
	mustFail("running daemon", "theme", "dev", "trace", "--sim", "--target", "monitor")
	mustFail("no such file", "theme", "check", filepath.Join(sources, "trace.frag"))
	assertMissing(t, sources)
	kitSpec := filepath.Join(sources, "cantrip", "spec.md")
	assertKit := func() {
		t.Helper()
		if got, err := os.ReadFile(kitSpec); err != nil || string(got) != themes.Spec() {
			t.Fatalf("managed spec does not match theme spec: %v", err)
		}
		if err := os.Remove(kitSpec); err != nil {
			t.Fatal(err)
		}
	}
	if out := must("theme", "path"); strings.TrimSpace(out) != sources {
		t.Fatalf("theme path = %q", out)
	}
	assertKit()
	guide := filepath.Join(sources, "README.md")
	data, err := os.ReadFile(guide)
	if err != nil || string(data) != themes.Spec() {
		t.Fatalf("guide differs from spec: %v", err)
	}
	if err := os.WriteFile(guide, []byte("author notes"), 0600); err != nil {
		t.Fatal(err)
	}
	must("theme", "new", "trace")
	assertKit()
	must("theme", "fork", "horizon", "art")
	assertKit()
	must("theme", "fork", "custom/art", "copy")
	assertKit()
	mustFail("exists", "theme", "new", "trace")
	if err := os.Remove(kitSpec); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(guide)
	if err != nil || string(data) != "author notes" {
		t.Fatalf("author notes overwritten: %v, %s", err, data)
	}
	var catalog themeCatalog
	if err := json.Unmarshal([]byte(must("theme", "list", "--json")), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.BuiltinStyles) != len(config.GlowStyles)+1 || len(catalog.CustomStyles) != 3 {
		t.Fatalf("bad catalog: %+v", catalog)
	}
	for i, slug := range []string{"art", "copy", "trace"} {
		row := catalog.CustomStyles[i]
		if row.ID != "custom/"+slug || row.Status != "unchecked" || row.SourcePath != filepath.Join(sources, slug+".frag") {
			t.Errorf("bad catalog row: %+v", row)
		}
	}
	mustFail("theme dev", "demo", "--style", "custom/trace")
	must("theme", "spec")
	mustFail("running daemon", "theme", "dev", "trace", "--sim", "--target", "monitor")
	assertMissing(t, kitSpec)

	kit := filepath.Dir(kitSpec)
	if err := os.Rename(kit, kit+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(kit, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, kitSpec, "personal spec", 0600)
	for _, args := range [][]string{{"theme", "path"}, {"theme", "new", "after-collision"}, {"theme", "fork", "horizon", "another-fork"}} {
		stdout, stderr, err := run(args...)
		if err != nil || stdout == "" || !strings.Contains(stderr, "move") || !strings.Contains(stderr, "cantrip theme path") {
			t.Fatalf("%v: expected a usable command and retry warning, got stdout=%q stderr=%q err=%v", args, stdout, stderr, err)
		}
	}
	data, err = os.ReadFile(kitSpec)
	if err != nil || string(data) != "personal spec" {
		t.Fatalf("kit conflict was overwritten: %v, %s", err, data)
	}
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
				if err := json.Unmarshal(out, &catalog); err != nil || len(catalog.BuiltinStyles) != len(config.GlowStyles)+1 || catalog.CustomStyles == nil || len(catalog.CustomStyles) != 0 {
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

func TestThemeCatalogReportsConfigurationErrors(t *testing.T) {
	bin := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	path := filepath.Join(dir, "config.toml")
	for _, test := range []struct{ name, contents, style, missing, first, diagnostic string }{
		{"unrelated validation error", "glow_style = 'tesla'\npaste_mode = 'invalid'\n", "tesla", "", "tesla", "paste_mode"},
		{"missing custom with validation error", "glow_style = 'custom/trace'\npaste_mode = 'invalid'\n", "custom/trace", "custom/trace", "horizon", "paste_mode"},
		{"malformed TOML", "glow_style = 'orbit'\n[asr\n", "", "", "horizon", "toml"},
		{"undecodable TOML", "glow_style = 'orbit'\nsounds = []\n", "", "", "horizon", "sounds"},
	} {
		t.Run(test.name, func(t *testing.T) {
			writeFile(t, path, test.contents, 0600)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "theme", "list", "--json")
			cmd.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_CONFIG=" + path}
			out, err := cmd.Output()
			var got themeCatalog
			if err != nil || json.Unmarshal(out, &got) != nil {
				t.Fatalf("catalog: %v, %s", err, out)
			}
			if got.ConfiguredStyle != test.style || got.MissingConfiguredStyle != test.missing ||
				len(got.ShortList) == 0 || got.ShortList[0] != test.first || !strings.Contains(got.ConfigurationError, test.diagnostic) {
				t.Fatalf("configured=%q missing=%q shortlist=%v diagnostic=%q", got.ConfiguredStyle, got.MissingConfiguredStyle, got.ShortList, got.ConfigurationError)
			}
		})
	}
}

func TestThemeCatalogSeparatesIdleDaemonDiagnosticFromCurrentRevision(t *testing.T) {
	bin := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sock := filepath.Join(dir, "d.sock")
	sources, cache := filepath.Join(dir, "source"), filepath.Join(dir, "cache", "cantrip", "themes")
	if err := os.Mkdir(sources, 0700); err != nil {
		t.Fatal(err)
	}
	store := themes.Store{Sources: sources, Cache: cache}
	path, err := store.WriteSource("trace", []byte("broken source"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	writeFile(t, cfg, `glow_style = "custom/trace"`, 0600)
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			var req struct{ Command string }
			if json.NewDecoder(conn).Decode(&req) == nil {
				res := daemon.Response{Error: "reload refused"}
				if req.Command == "theme_roots" {
					roots := localThemeRoots(store)
					res = daemon.Response{OK: true, ThemeRoots: &roots, State: &daemon.StateSnapshot{
						Phase: "idle", ThemeStyle: "custom/trace", ThemeStatus: "failed", ThemeError: "old fragment error",
					}}
				}
				_ = json.NewEncoder(conn).Encode(res)
			}
			_ = conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := func(args ...string) *exec.Cmd {
		c := exec.CommandContext(ctx, bin, args...)
		c.Env = []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir, "XDG_STATE_HOME=" + dir,
			"XDG_CACHE_HOME=" + filepath.Join(dir, "cache"), "CANTRIP_CONFIG=" + cfg, "CANTRIP_SOCK=" + sock,
			"CANTRIP_HYPR_LUA=" + filepath.Join(dir, "hypr.lua"), "CANTRIP_THEMES_DIR=" + sources,
			"CANTRIP_HOST_SOCK=" + filepath.Join(dir, "host.sock")}
		return c
	}
	catalog := func() themeCatalog {
		t.Helper()
		out, err := command("theme", "list", "--json").Output()
		var got themeCatalog
		if err != nil || json.Unmarshal(out, &got) != nil || len(got.CustomStyles) != 1 {
			t.Fatalf("catalog: %v, %s", err, out)
		}
		return got
	}
	before := catalog().CustomStyles[0]
	writeFile(t, path, string(themes.StarterSource()), 0600)
	after := catalog().CustomStyles[0]
	if before.Thumbnail.Revision == after.Thumbnail.Revision || after.Thumbnail.Status != "unchecked" || after.Thumbnail.Diagnostic != "" ||
		after.RunningSession == nil || after.RunningSession.Error != "old fragment error" || after.Error != after.RunningSession.Error {
		t.Fatalf("current revision has stale diagnostics or lost old metadata: %+v", after)
	}
	out, err := command("config", "set", "glow_style", "tesla", "--json").Output()
	var selection themeSelectionResult
	if err == nil || json.Unmarshal(out, &selection) != nil || !selection.Saved || selection.Reloaded || selection.Error == "" {
		t.Fatalf("saved-but-not-reloaded response: %v, %s", err, out)
	}
	writeFile(t, cfg, `glow_style = "custom/trace"`, 0600)
	if got := catalog().ShortList; len(got) < 2 || got[0] != "tesla" || got[1] != "custom/trace" {
		t.Fatalf("reload failure lost the saved choice: %v", got)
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

// The child blocks only the refresh worker, not the daemon or its environment.
func TestServeBlockedThemeAuthorKitProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != "block-author-kit" {
		return
	}
	runServe(func(store themes.Store) {
		fmt.Fprintln(os.Stderr, "fixture author kit refresh blocked")
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "fixture refresh gate:", err)
			return
		}
		refreshThemeAuthorKit(store)
		fmt.Fprintln(os.Stderr, "fixture author kit refresh finished")
	})
}

func TestServeRefreshesThemeAuthorKitWithCompletedSetup(t *testing.T) {
	bin := buildTestBin(t)
	for _, name := range []string{"upgrade", "collision"} {
		t.Run(name, func(t *testing.T) {
			dir := shortPrivateTempDir(t)
			sock := filepath.Join(dir, "d.sock")
			cfg := filepath.Join(dir, "config.toml")
			state := filepath.Join(dir, "state")
			sources := filepath.Join(dir, "themes")
			kitSpec := filepath.Join(sources, "cantrip", "spec.md")
			readme := filepath.Join(sources, "README.md")
			env := []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir, "XDG_STATE_HOME=" + state,
				"CANTRIP_SOCK=" + sock, "CANTRIP_CONFIG=" + cfg, "CANTRIP_THEMES_DIR=" + sources,
				"CANTRIP_HOST_SOCK=" + filepath.Join(dir, "absent-host.sock")}
			prepareActivatedThemeTestSetup(t, bin, env)
			assertMissing(t, sources)
			if err := os.Mkdir(sources, 0700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, readme, "author notes", 0600)
			personal := filepath.Join(sources, "personal.frag")
			writeFile(t, personal, "personal shader", 0600)
			if name == "collision" {
				if err := os.Mkdir(filepath.Dir(kitSpec), 0700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, kitSpec, "personal spec", 0600)
			}
			setupRecord := filepath.Join(state, "cantrip", "setup.json")
			before := make(map[string][]byte)
			for _, path := range []string{setupRecord, cfg, readme, personal} {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				before[path] = data
			}
			proc := exec.Command(bin, "serve")
			var release io.WriteCloser
			if name == "upgrade" {
				proc = exec.Command(os.Args[0], "-test.run=^TestServeBlockedThemeAuthorKitProcess$", "--", "block-author-kit")
				var err error
				release, err = proc.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = release.Close() })
			}
			proc.Env = env
			stderr := startTestDaemonProcess(t, proc, sock, "status")
			want := themes.Spec()
			if name == "upgrade" {
				awaitFixtureFileContains(t, stderr, "fixture author kit refresh blocked")
				assertMissing(t, kitSpec)
				if res, err := daemon.SendCommand(sock, "status"); err != nil || !res.OK || res.Phase != "idle" {
					t.Fatalf("daemon did not answer status while the author kit refresh was blocked: %+v, %v", res, err)
				}
				if err := release.Close(); err != nil {
					t.Fatal(err)
				}
				awaitFixtureFileContains(t, stderr, "fixture author kit refresh finished")
			} else {
				awaitFixtureFileContains(t, stderr, "cannot refresh theme author kit")
				want = "personal spec"
				assertMissing(t, filepath.Join(filepath.Dir(kitSpec), "builtin"))
			}
			if got, err := os.ReadFile(kitSpec); err != nil || string(got) != want {
				t.Fatalf("unexpected managed spec after serve: %v", err)
			}
			for path, want := range before {
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
					t.Fatalf("serve changed %s: %v", path, err)
				}
			}
		})
	}
}

func prepareActivatedThemeTestSetup(t *testing.T, bin string, env []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, append([]string{"setup"}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("setup %v: %v\n%s", args, err, out)
		}
		return out
	}
	status := func() setup.Status {
		t.Helper()
		var st setup.Status
		if err := json.Unmarshal(run("--status", "--json"), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	run("--prepare")
	st := status()
	for _, step := range st.Steps {
		if st.Outcomes[step.ID] != "" {
			continue
		}
		if runtime.GOOS == "linux" && step.ID == "hypr-lua" {
			// Generate the setup-owned Lua, but leave the optional include disabled.
			run("--linux-effect", "lua-install")
		}
		outcome := setup.Completed
		if step.Optional {
			outcome = setup.Declined
		}
		run("--record-step", step.ID, string(outcome))
	}
	if runtime.GOOS == "linux" {
		run("--linux-effect", "activation-verified")
	}
	if st := status(); st.Kind != setup.Current || !st.CanRun || st.NextStep != "" || st.ActivationPending {
		t.Fatalf("expected fully activated setup before serve: %+v", st)
	}
}

func awaitFixtureFileContains(t *testing.T, path, want string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), want) {
			return
		}
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("fixture did not produce the expected contents in %s", path)
		}
	}
}

func startTestDaemon(t *testing.T, bin, sock string, env []string, readinessRPC string) {
	t.Helper()
	prepareTestSetup(t, bin, env)
	startPreparedTestDaemon(t, bin, sock, env, readinessRPC)
}

func startPreparedTestDaemon(t *testing.T, bin, sock string, env []string, readinessRPC string) {
	t.Helper()
	proc := exec.Command(bin, "serve")
	proc.Env = env
	startTestDaemonProcess(t, proc, sock, readinessRPC)
}

func startTestDaemonProcess(t *testing.T, proc *exec.Cmd, sock, readinessRPC string) string {
	t.Helper()
	stderr, err := os.CreateTemp(t.TempDir(), "daemon-stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	proc.Stderr = stderr
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- proc.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = proc.Process.Kill()
		<-done
		if t.Failed() {
			if data, err := os.ReadFile(stderr.Name()); err == nil && len(data) != 0 {
				t.Logf("fixture daemon stderr: %s", data)
			}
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
			return stderr.Name()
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
	kitSpec := filepath.Join(dir, ".config", "cantrip", "themes", "cantrip", "spec.md")
	awaitFixtureFileContains(t, kitSpec, themes.Spec())
	if err := os.Remove(kitSpec); err != nil {
		t.Fatal(err)
	}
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
	assertMissing(t, kitSpec)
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
	kitSpec := filepath.Join(sources, "cantrip", "spec.md")
	if err := os.Remove(kitSpec); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"trace", "custom/trace", filepath.Join(sources, "trace.frag")} {
		if out, err := run("theme", "check", input); err != nil {
			t.Fatalf("check %s: %v: %s", input, err, out)
		}
	}
	assertMissing(t, kitSpec)
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatal("check populated the selection cache")
	}
	if out, err := run("config", "set", "glow_style", "custom/trace"); err != nil || !bytes.Contains(out, []byte("Configured")) {
		t.Fatalf("offline selection: %v: %s", err, out)
	}
	var saved themeSelectionResult
	if out, err := run("config", "set", "glow_style", "custom/trace", "--json"); err != nil || json.Unmarshal(out, &saved) != nil ||
		!saved.Saved || saved.Reloaded || saved.ThumbnailRequest == nil || saved.ThumbnailRequest.ID != "custom/trace" {
		t.Fatalf("offline custom selection proof: %v: %s", err, out)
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
	writeFile(t, filepath.Join(sources, "trace.frag"), string(themes.StarterSource())+"\n// edited after save", 0600)
	var thumb themes.ThumbnailResult
	if out, err := run("theme", "thumbnail", "custom/trace", "--revision", saved.ThumbnailRequest.Revision, "--allow-custom"); err != nil || json.Unmarshal(out, &thumb) != nil || thumb.Status != "obsolete" || thumb.Path != "" {
		t.Fatalf("selection consent followed the edited source: %v: %s", err, out)
	}
}
