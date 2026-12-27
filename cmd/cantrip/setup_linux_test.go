package main

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/config"
)

const legacySetupConfig = "endpoint = \"https://recognizer.invalid/v1/audio/transcriptions\"\nmodel = \"legacy\"\n[postprocess]\nenabled = true\n"

func TestConfigInitLocalPreservesExistingConfig(t *testing.T) {
	bin := buildTestBin(t)
	for _, tc := range []struct {
		name, initial, override, mode string
		bundled, cleanup              bool
	}{
		{name: "fresh", mode: "local", bundled: true},
		{name: "legacy", initial: legacySetupConfig, mode: "auto", cleanup: true},
		{name: "fresh routing override", override: "remote"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.toml")
			if tc.initial != "" {
				writeFile(t, path, tc.initial, 0o600)
			}
			for range 2 {
				cmd := exec.Command(bin, "config", "init-local")
				cmd.Env = []string{"HOME=" + dir, "CANTRIP_CONFIG=" + path, "CANTRIP_ASR_MODE=" + tc.override, "CANTRIP_ASR_PREFER=remote"}
				out, err := cmd.CombinedOutput()
				if tc.mode == "" {
					if err == nil || !strings.Contains(string(out), "CANTRIP_ASR_MODE") {
						t.Fatalf("override: %v\n%s", err, out)
					}
					assertMissing(t, path)
					return
				}
				var expected struct {
					Bundled       bool   `json:"bundled"`
					Mode          string `json:"asr_mode"`
					LocalEndpoint string `json:"local_endpoint"`
					LocalModel    string `json:"local_model"`
					Cleanup       bool   `json:"postprocess_enabled"`
				}
				endpoint, model := config.Default().ResolvedLocalASR()
				if err != nil || json.Unmarshal(out, &expected) != nil || expected.Bundled != tc.bundled || expected.Mode != tc.mode ||
					expected.LocalEndpoint != endpoint || expected.LocalModel != model || expected.Cleanup != tc.cleanup {
					t.Fatalf("config init-local: %v\n%s", err, out)
				}
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.initial != "" {
				if string(raw) != tc.initial {
					t.Fatal("changed the existing config")
				}
			} else if !strings.Contains(string(raw), `mode = "local"`) || !strings.Contains(string(raw), "enabled = false") {
				t.Fatal("missing explicit local-only config")
			}
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("config not owner-only: %v, %v", info, err)
			}
		})
	}
}

func TestConfigInitLocalRejectsExtraArguments(t *testing.T) {
	bin, home := buildTestBin(t), t.TempDir()
	cmd := exec.Command(bin, "config", "init-local", "extra")
	cmd.Env = []string{"HOME=" + home}
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 || !strings.Contains(string(out), "cantrip config init-local") {
		t.Fatalf("extra arguments: %v\n%s", err, out)
	}
	assertMissing(t, filepath.Join(home, ".config/cantrip/config.toml"))
}

func TestMakeSetupAndUninstall(t *testing.T) {
	for _, tc := range []struct {
		name, marker string
	}{
		{"plain", ""}, {"omarchy", "omarchy"}, {"remote only", "configured"}, {"hyprland 0.57 bind report", "hyprland-0.57"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupFixture(t, tc.marker)
			cfgPath := filepath.Join(f.home, ".config/cantrip/config.toml")
			out, err := f.runMake("setup")
			if err != nil {
				t.Fatalf("make setup: %v\n%s", err, out)
			}
			if !strings.Contains(out, "test-branch") || !strings.Contains(out, "make update") {
				t.Fatalf("missing checkout warning:\n%s", out)
			}
			if !strings.Contains(f.calls(t), "hyprctl -j binds\n") {
				t.Fatal("setup did not query the loaded bindings")
			}
			bin := filepath.Join(f.home, ".local/bin/cantrip")
			overlay := filepath.Join(f.home, ".local/share/cantrip/overlay")
			plugin := filepath.Join(f.home, ".config/omarchy/plugins/idlehands.cantrip")
			if link, err := os.Readlink(plugin); err != nil || link != filepath.Join(f.home, ".local/share/cantrip/omarchy-plugin") {
				t.Fatalf("installed plugin: %s, %v", link, err)
			}
			const put = "omarchy bar put idlehands.cantrip\n"
			if strings.Contains(f.calls(t), put) != (tc.marker == "omarchy") {
				t.Fatalf("setup and putting the widget on the Omarchy bar disagree:\n%s", f.calls(t))
			}
			renderer := filepath.Join(f.home, ".local/lib/cantrip/cantrip-theme-render")
			assets := map[string]string{
				"overlay/shell.qml": filepath.Join(overlay, "shell.qml"), "overlay/GlowEffect.qml": filepath.Join(overlay, "GlowEffect.qml"),
				"bin/edge-glow.frag.qsb": filepath.Join(overlay, "edge-glow.frag.qsb"), "bin/cantrip-theme-render": renderer,
			}
			f.assertStagedAssets(t, assets)
			unitPath := filepath.Join(f.home, ".config/systemd/user/cantrip-asr.service")
			if tc.marker == "configured" {
				assertMissing(t, unitPath)
				if strings.Contains(f.calls(t), "cantrip-asr.service") || strings.Contains(f.calls(t), "curl ") {
					t.Fatal("remote-only setup managed the bundled recognizer or queried a provider")
				}
			} else if unit, err := os.ReadFile(unitPath); err != nil || !strings.Contains(string(unit), "ExecStart=\""+filepath.Join(f.tools, "uv")+"\" run --locked") {
				t.Fatalf("ASR unit: %v\n%s", err, unit)
			}
			cfg, err := os.ReadFile(cfgPath)
			if err != nil || tc.marker == "configured" && string(cfg) != legacySetupConfig {
				t.Fatalf("config missing or replaced: %v", err)
			}
			if out, err := f.runMake("setup"); err != nil {
				t.Fatalf("setup rerun: %v\n%s", err, out)
			}
			stateFile := filepath.Join(f.runtimeDir, "cantrip-state.json")
			writeFile(t, stateFile, `{"last_text":"private"}`, 0o600)
			// The source update stages prebuilt renderer assets over the old install.
			for _, path := range assets {
				writeFile(t, path, "old asset", 0o644)
			}
			if out, err := f.runMake("install-built"); err != nil {
				t.Fatalf("install-built upgrade: %v\n%s", err, out)
			}
			f.assertStagedAssets(t, assets)
			out, err = f.runMake("uninstall")
			if err != nil {
				t.Fatalf("uninstall: %v\n%s", err, out)
			}
			for _, token := range []string{"XDG_RUNTIME_DIR", "cantrip-state.json", "CANTRIP_STATE_FILE"} {
				if !strings.Contains(out, token) {
					t.Errorf("uninstall privacy guidance omitted %s", token)
				}
			}
			for _, path := range []string{bin, renderer, overlay, plugin} {
				assertMissing(t, path)
			}
			if got, err := os.ReadFile(cfgPath); err != nil || !bytes.Equal(got, cfg) {
				t.Fatalf("user config changed: %v", err)
			}
			if got, err := os.ReadFile(stateFile); err != nil || string(got) != `{"last_text":"private"}` {
				t.Fatalf("private state was not retained: %v", err)
			}
		})
	}
}

func TestMakeSetupFinishesWhenTheBarRefusesTheWidget(t *testing.T) {
	f := setupFixture(t, "bar-put-fails")
	if out, err := f.runMake("setup"); err != nil || !strings.Contains(out, "run omarchy bar put idlehands.cantrip") {
		t.Fatalf("setup: %v\n%s", err, out)
	}
}

func TestMakeSetupFindsQSBOverrideOnPath(t *testing.T) {
	f := setupFixture(t, "no-session")
	f.qsb = "qsb"
	// The simulated missing session stops setup just after prerequisites.
	if out, err := f.runMake("setup"); err == nil || !strings.Contains(out, "no Hyprland Wayland session") {
		t.Fatalf("setup did not pass the tool check with CANTRIP_QSB=qsb: %v\n%s", err, out)
	}
}

func TestMakeSetupRefusesUnusableDesktop(t *testing.T) {
	for _, tc := range []struct {
		marker, called, notCalled, remedy, badRemedy string
		installed                                    bool
	}{
		{marker: "no-qsb", notCalled: "hyprctl -j monitors\n", remedy: "qt6-shadertools"},
		{marker: "no-session", notCalled: "hyprctl -j monitors\n", remedy: "Hyprland"},
		{marker: "bad-environment", called: "systemctl --user show-environment\n", notCalled: "pactl info\n", remedy: "systemctl --user import-environment WAYLAND_DISPLAY HYPRLAND_INSTANCE_SIGNATURE"},
		{marker: "no-pulse", called: "pactl info\n", notCalled: "pactl get-default-source\n", remedy: "pipewire-pulse"},
		{marker: "no-mic", called: "pactl get-default-source\n", notCalled: "pactl get-source-mute"},
		{marker: "muted-mic", called: "pactl get-source-mute fake-microphone\n", notCalled: "systemctl --user enable", remedy: "pactl set-source-mute @DEFAULT_SOURCE@ 0"},
		{marker: "unknown-mute", called: "pactl get-source-mute fake-microphone\n", notCalled: "systemctl --user enable", remedy: "pactl get-source-mute @DEFAULT_SOURCE@", badRemedy: "cantrip setup"},
		{marker: "no-curl", notCalled: "systemctl --user restart cantrip-asr.service", remedy: "curl", installed: true},
		{marker: "no-journalctl", notCalled: "systemctl --user restart cantrip-asr.service", remedy: "journalctl", installed: true},
		{marker: "no-uv", notCalled: "systemctl --user restart cantrip-asr.service", remedy: "uv", installed: true},
		{marker: "bad-model", called: "systemctl --user restart cantrip-asr.service\n", notCalled: "curl ", remedy: "journalctl --user -u cantrip-asr.service -n 50 --no-pager", installed: true},
		{marker: "inactive-asr", called: "systemctl --user restart cantrip-asr.service\n", notCalled: "curl ", remedy: "local recognizer failed to start", installed: true},
		{marker: "bad-health", called: "http://127.0.0.1:8786/health\n", notCalled: "systemctl --user restart cantrip-overlay.service cantrip.service", remedy: "journalctl --user -u cantrip-asr.service -n 50 --no-pager", installed: true},
		{marker: "unrelated-health", called: "http://127.0.0.1:8786/health\n", notCalled: "systemctl --user restart cantrip-overlay.service cantrip.service", remedy: "local recognizer not verified", installed: true},
		{marker: "missing-health-invocation", called: "http://127.0.0.1:8786/health\n", notCalled: "systemctl --user restart cantrip-overlay.service cantrip.service", installed: true},
		{marker: "wrong-health-model", called: "http://127.0.0.1:8786/health\n", notCalled: "systemctl --user restart cantrip-overlay.service cantrip.service", installed: true},
		{marker: "no-unit-invocation", called: "systemctl --user show -p InvocationID --value cantrip-asr.service\n", notCalled: "curl ", installed: true},
		{marker: "no-bind", called: "hyprctl reload\n", remedy: "hotkey not verified", installed: true},
		{marker: "conflict", called: "hyprctl -j binds\n", notCalled: "systemd-run", remedy: "hyprctl -j binds"},
		{marker: "busy", called: "cantrip status --json --no-health\n", notCalled: "go build"},
		{marker: "unreachable", called: "cantrip status --json --no-health\n", notCalled: "go build", remedy: "systemctl --user status cantrip.service"},
		{marker: "became-busy", called: "go build", notCalled: "cantrip config init-local\n"},
		{marker: "crash-loop", called: "systemctl --user show -p ActiveState --value cantrip.service\n", notCalled: "systemctl --user stop cantrip.service", remedy: "systemctl --user stop cantrip.service"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			f := setupFixture(t, tc.marker)
			out, err := f.runMake("setup")
			if err == nil {
				t.Fatalf("setup succeeded:\n%s", out)
			}
			calls := f.calls(t)
			if tc.called != "" && !strings.Contains(calls, tc.called) || tc.notCalled != "" && strings.Contains(calls, tc.notCalled) {
				t.Fatalf("expected call %q and no call %q:\n%s", tc.called, tc.notCalled, calls)
			}
			if tc.remedy != "" && !strings.Contains(out, tc.remedy) {
				t.Fatalf("missing remedy %q:\n%s", tc.remedy, out)
			}
			if tc.badRemedy != "" && strings.Contains(out, tc.badRemedy) {
				t.Fatalf("recommended unavailable command %q:\n%s", tc.badRemedy, out)
			}
			if tc.installed {
				if _, err := os.Stat(filepath.Join(f.home, ".local/bin/cantrip")); err != nil || !strings.Contains(out, "cantrip setup") {
					t.Fatalf("staged setup must remain retryable: %v\n%s", err, out)
				}
			} else {
				assertMissing(t, filepath.Join(f.home, ".local/bin/cantrip"))
			}
		})
	}
}

func TestMakeSetupChecksEffectiveDaemonRouteOnRetry(t *testing.T) {
	for _, override := range []string{"override-mode", "override-endpoint", "override-model", "override-cleanup"} {
		t.Run(override, func(t *testing.T) {
			f := setupFixture(t, override)
			for range 2 {
				out, err := f.runMake("setup")
				if err == nil || !strings.Contains(out, "systemctl --user cat cantrip.service") {
					t.Fatalf("setup with a service override: %v\n%s", err, out)
				}
				for _, secret := range []string{"PRIVATE-TRANSCRIPT", "private-endpoint.invalid", "private-model"} {
					if strings.Contains(out, secret) {
						t.Fatalf("setup leaked %q", secret)
					}
				}
				if calls := f.calls(t); !strings.Contains(calls, "systemctl --user restart cantrip-overlay.service cantrip.service\n") || strings.Contains(calls, "hyprctl reload\n") {
					t.Fatalf("did not verify the running daemon before verifying the binding:\n%s", calls)
				}
			}
		})
	}
}

func TestMakeSetupModelWait(t *testing.T) {
	const restart = "systemctl --user restart cantrip-asr.service"
	const logs = "journalctl --user -u cantrip-asr.service -n 50 --no-pager"
	t.Run("healthy invocation without readable journal", func(t *testing.T) {
		f := setupFixture(t, "unreadable-journal")
		if out, err := f.runMake("setup"); err != nil {
			t.Fatalf("setup: %v\n%s", err, out)
		}
		if calls := f.calls(t); !strings.Contains(calls, "_SYSTEMD_INVOCATION_ID=fake-invocation\n") ||
			!strings.Contains(calls, "http://127.0.0.1:8786/health\n") ||
			!strings.Contains(calls, "systemctl --user restart cantrip-overlay.service cantrip.service\n") {
			t.Fatalf("setup did not verify local health and start the client:\n%s", calls)
		}
	})
	t.Run("ready after original deadline", func(t *testing.T) {
		f := setupFixture(t, "slow-model")
		if out, err := f.runMake("setup"); err != nil {
			t.Fatalf("setup: %v\n%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(f.home, "model-downloaded")); err != nil {
			t.Fatalf("setup completed before the simulated download: %v", err)
		}
		if calls := f.calls(t); !strings.Contains(calls, "http://127.0.0.1:8786/health\n") {
			t.Fatalf("setup did not verify local health:\n%s", calls)
		}
	})
	for _, change := range []string{"unchanged", "still downloading dependencies", "server upgrade", "unit upgrade", "failed service"} {
		t.Run(change, func(t *testing.T) {
			marker := "loading-model"
			if change == "still downloading dependencies" {
				marker = "loading-dependencies"
			}
			f := setupFixture(t, marker)
			if out, err := f.runMake("setup"); err == nil || !strings.Contains(out, logs) || !strings.Contains(out, restart) {
				t.Fatalf("want model wait failure with recovery commands: %v\n%s", err, out)
			}
			if got := strings.Count(f.calls(t), restart+"\n"); got != 1 {
				t.Fatalf("initial install restarted the local recognizer %d times, wanted 1", got)
			}
			switch change {
			case "server upgrade":
				writeFile(t, filepath.Join(f.work, "local-asr/server.py"), "upgraded\n", 0o644)
			case "unit upgrade":
				path := filepath.Join(f.work, "systemd/cantrip-asr.service")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, path, string(data)+"\n[Unit]\nDescription=Updated local recognizer\n", 0o644)
			case "failed service":
				writeFile(t, filepath.Join(f.home, "failed-asr/.marker"), "", 0o600)
			}
			if out, err := f.runMake("setup"); err == nil || !strings.Contains(out, logs) || !strings.Contains(out, restart) {
				t.Fatalf("want model wait failure with recovery commands on retry: %v\n%s", err, out)
			}
			wantRestarts := 1
			if change == "server upgrade" || change == "unit upgrade" || change == "failed service" {
				wantRestarts = 2
			}
			if got := strings.Count(f.calls(t), restart+"\n"); got != wantRestarts {
				t.Fatalf("local recognizer restarted %d times, wanted %d", got, wantRestarts)
			}
			// A restart without a reload keeps a replaced unit's old definition.
			if got := strings.Count(f.calls(t), "systemctl --user daemon-reload\n"+restart+"\n"); got != wantRestarts {
				t.Fatalf("restarted the local recognizer without reloading units first:\n%s", f.calls(t))
			}
		})
	}
}

// systemd does not unescape $$ in an executable path, so a unit rendered from a
// path with $ would name a file that does not exist.
func TestRenderUnitRefusesDollarInPaths(t *testing.T) {
	for _, paths := range [][2]string{{"/tmp/can$trip", "/usr/bin/uv"}, {"/usr", "/opt/u$v/uv"}} {
		out, err := exec.Command("bash", "../../scripts/render-unit.sh", "../../systemd/cantrip-asr.service", paths[0], paths[1]).CombinedOutput()
		if err == nil || strings.Contains(string(out), "ExecStart") {
			t.Fatalf("rendered a unit for %q: %v\n%s", paths, err, out)
		}
	}
}

func TestMakeUninstallStopsServicesWithoutTheExecutable(t *testing.T) {
	f := setupFixture(t, "")
	if out, err := f.runMake("setup"); err != nil {
		t.Fatalf("make setup: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(f.home, ".local/bin/cantrip")); err != nil {
		t.Fatal(err)
	}
	if out, err := f.runMake("uninstall"); err != nil {
		t.Fatalf("uninstall: %v\n%s", err, out)
	}
	for _, unit := range []string{"cantrip.service", "cantrip-overlay.service", "cantrip-asr.service"} {
		assertMissing(t, filepath.Join(f.home, ".config/systemd/user", unit))
		assertMissing(t, filepath.Join(f.home, unit+".enabled"))
	}
	assertMissing(t, filepath.Join(f.home, "daemon-running"))
}

func TestMakeSetupDryRunDoesNotInvokeSetup(t *testing.T) {
	f := setupFixture(t, "")
	if out, err := f.runMake("build"); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(f.home, "calls")); err != nil {
		t.Fatal(err)
	}
	if out, err := f.runMake("-n", "setup"); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	assertMissing(t, filepath.Join(f.home, "calls"))
	assertMissing(t, filepath.Join(f.home, ".config"))
}

func TestMakeInstallBuiltMissingArtifactLeavesInstallAlone(t *testing.T) {
	for _, missing := range []string{"bin/cantrip", "overlay/shell.qml", "overlay/GlowEffect.qml", "bin/edge-glow.frag.qsb", "bin/cantrip-theme-render"} {
		t.Run(missing, func(t *testing.T) {
			f := setupFixture(t, "omarchy")
			if out, err := f.runMake("build"); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			if err := os.Remove(filepath.Join(f.work, missing)); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(f.home, ".local/bin/cantrip")
			writeFile(t, bin, "old binary", 0o755)
			before := f.calls(t)
			if out, err := f.runMake("install-built"); err == nil {
				t.Fatalf("install-built without %s succeeded:\n%s", missing, out)
			}
			if got, err := os.ReadFile(bin); err != nil || string(got) != "old binary" {
				t.Fatalf("existing binary replaced: %v", err)
			}
			if got, err := os.Readlink(filepath.Join(f.home, ".local/share/cantrip/overlay")); err != nil || got != filepath.Join(f.work, "overlay") {
				t.Fatalf("existing overlay link changed: %q, %v", got, err)
			}
			if got := f.calls(t); got != before {
				t.Fatalf("install tools invoked without %s:\n%s", missing, got)
			}
		})
	}
}

type linuxSetupFixture struct{ home, work, tools, runtimeDir, qsb string }

func (f linuxSetupFixture) assertStagedAssets(t *testing.T, assets map[string]string) {
	t.Helper()
	for source, installed := range assets {
		want, err := os.ReadFile(filepath.Join(f.work, source))
		if err != nil || len(want) == 0 {
			t.Fatalf("build asset %s: %v", source, err)
		}
		if got, err := os.ReadFile(installed); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("staged %s differs from the build: %v", installed, err)
		}
	}
}

func (f linuxSetupFixture) runMake(args ...string) (string, error) {
	cmd := exec.Command("make", append([]string{"--no-print-directory"}, args...)...)
	cmd.Dir = f.work
	cmd.Env = f.env()
	cmd.Stdin = strings.NewReader("yes\n")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f linuxSetupFixture) env() []string {
	return []string{"HOME=" + f.home, "PATH=" + f.tools, "XDG_RUNTIME_DIR=" + f.runtimeDir,
		"XDG_STATE_HOME=" + filepath.Join(f.home, "state"), "WAYLAND_DISPLAY=wayland-test", "HYPRLAND_INSTANCE_SIGNATURE=test",
		"BASH_ENV=" + filepath.Join(f.tools, "clock.bash"), "CANTRIP_QSB=" + f.qsb}
}

func (f linuxSetupFixture) calls(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func setupFixture(t *testing.T, marker string) linuxSetupFixture {
	t.Helper()
	root := shortPrivateTempDir(t)
	f := linuxSetupFixture{
		home: filepath.Join(root, "home"), work: filepath.Join(root, "src"),
		tools: filepath.Join(root, "fake"), runtimeDir: filepath.Join(root, "run"),
	}
	f.qsb = filepath.Join(f.tools, "qsb")
	if err := os.MkdirAll(f.runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if marker != "no-session" {
		ln, err := net.Listen("unix", filepath.Join(f.runtimeDir, "wayland-test"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
	}
	repo := filepath.Join("..", "..")
	for _, path := range []string{"Makefile", "scripts/linux.sh", "scripts/render-unit.sh", "packaging/linux/cantrip.desktop", "packaging/linux/cantrip.png", "systemd/cantrip.service", "systemd/cantrip-asr.service", "systemd/cantrip-overlay.service", "overlay/shell.qml", "overlay/GlowEffect.qml", "overlay/cantrip-theme-render.cpp", "LICENSE", "THIRD_PARTY_NOTICES.md", "local-asr/pyproject.toml", "local-asr/uv.lock"} {
		data, err := os.ReadFile(filepath.Join(repo, path))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.work, path), string(data), 0o644)
	}
	git(t, f.work, "init", "--quiet", "-b", "test-branch")
	for _, path := range []string{"omarchy-plugin/Panel.qml", "omarchy-plugin/manifest.json", "local-asr/server.py"} {
		writeFile(t, filepath.Join(f.work, path), "visualization fixture\n", 0o644)
	}
	writeFile(t, filepath.Join(f.home, marker, ".marker"), "", 0o600)
	if marker == "no-bind" {
		writeFile(t, filepath.Join(f.home, ".config/hypr/hyprland.lua"), "-- test config\n", 0o600)
	}
	if marker == "configured" {
		writeFile(t, filepath.Join(f.home, ".config/cantrip/config.toml"), legacySetupConfig, 0o600)
	}
	stub, err := os.ReadFile(filepath.Join(repo, "scripts/testdata/linux-tools"))
	if err != nil {
		t.Fatal(err)
	}
	// No compositor, user services, provider, audio, or real build tools on PATH.
	writeFile(t, filepath.Join(f.tools, "clock.bash"), `sleep() {
    SECONDS=$((SECONDS + 30))
    if ((SECONDS >= 3600)); then echo 'model wait exceeded the fixture deadline' >&2; exit 1; fi
    # The slow download finishes after the original 90-second setup deadline.
    if [[ -e $HOME/slow-model/.marker && $SECONDS -ge 150 ]]; then touch "$HOME/model-downloaded"; fi
}
`, 0o644)
	for _, tool := range strings.Fields("bash chmod cmp dirname env git grep id install jq make mkdir mktemp mv rm rmdir sed touch ln printf readlink") {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(f.tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go", "qsb", "g++", "pkg-config", "systemctl", "systemd-run", "hyprctl", "Hyprland", "journalctl", "quickshell", "pactl", "parec", "paplay", "curl", "wl-copy", "wl-paste", "wtype", "notify-send", "uv", "timeout", "uname"} {
		if marker == "no-"+name || marker == "configured" && (name == "uv" || name == "curl" || name == "journalctl") {
			continue
		}
		writeFile(t, filepath.Join(f.tools, name), string(stub), 0o755)
	}
	if marker == "omarchy" || marker == "bar-put-fails" {
		writeFile(t, filepath.Join(f.tools, "omarchy"), string(stub), 0o755)
		writeFile(t, filepath.Join(f.tools, "omarchy-shell"), string(stub), 0o755)
		writeFile(t, filepath.Join(f.tools, "omarchy-restart-shell"), string(stub), 0o755)
		legacy := filepath.Join(f.home, ".local/share/cantrip/overlay")
		if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(f.work, "overlay"), legacy); err != nil {
			t.Fatal(err)
		}
	}
	if marker == "busy" || marker == "unreachable" {
		writeFile(t, filepath.Join(f.work, "bin/cantrip"), string(stub), 0o755)
	}
	bin, err := os.ReadFile(buildTestBin(t))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.home, "test-cantrip"), string(bin), 0o755)
	f.services(t)
	return f
}
