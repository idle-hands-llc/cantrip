package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/daemon"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/setup"
)

func TestInstalledLinuxFirstRun(t *testing.T) {
	bin := buildTestBin(t)
	t.Run("config defaults", func(t *testing.T) {
		for _, entry := range os.Environ() {
			if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "CANTRIP_") {
				t.Setenv(key, "")
			}
		}
		const remoteConfig = `# User's remote recognizer
[asr]
mode = "remote"
remote_endpoint = "https://remote.invalid/v1/audio/transcriptions"
remote_model = "remote-model"
`
		local := asr.Target{Kind: "local", Endpoint: "http://127.0.0.1:8786/v1/audio/transcriptions", Model: "istupakov/parakeet-tdt-0.6b-v3-onnx"}
		for _, tc := range []struct {
			name, marker, mode string
			existing           string
			targets            []asr.Target
		}{
			{name: "fresh", marker: "desktop-bind", mode: "local", targets: []asr.Target{local}},
			{name: "implicit auto", marker: "configured", mode: "auto", existing: legacySetupConfig, targets: []asr.Target{
				{Kind: "remote", Endpoint: "https://recognizer.invalid/v1/audio/transcriptions", Model: "legacy"}, local,
			}},
			{name: "explicit remote", marker: "override-mode", mode: "remote", existing: remoteConfig, targets: []asr.Target{
				{Kind: "remote", Endpoint: "https://remote.invalid/v1/audio/transcriptions", Model: "remote-model"},
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := installedLinuxSetup(t, bin, tc.marker)
				path := f.configPath()
				if tc.mode == "remote" {
					writeFile(t, path, tc.existing, 0o600)
				}
				if out, err := f.run("no\n", "cantrip"); err != nil {
					t.Fatalf("installed first run: %v\n%s", err, out)
				}
				if st := f.status(t); st.Kind != setup.Current || st.ActivationPending {
					t.Fatalf("setup did not finish: %+v", st)
				}
				if tc.mode == "remote" {
					before := f.calls(t)
					out, err := f.run("refresh\nquit\n", "cantrip", "setup")
					if err != nil || !strings.Contains(out, "[model] — not applicable") {
						t.Fatalf("remote checklist: %v\n%s", err, out)
					}
					calls := strings.TrimPrefix(f.calls(t), before)
					if strings.Contains(calls, "curl ") || strings.Contains(calls, "cantrip-asr.service") {
						t.Fatalf("remote checklist contacted or managed a recognizer:\n%s", calls)
					}
				}
				body, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if tc.existing != "" && string(body) != tc.existing {
					t.Errorf("first run rewrote existing config:\n%s", body)
				}
				cfg, err := config.Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := cfg.EffectiveASRMode(); got != tc.mode {
					t.Errorf("effective ASR mode = %q, want %q", got, tc.mode)
				}
				if got := asr.ResolveTargets(cfg); !slices.Equal(got, tc.targets) {
					t.Errorf("ASR targets = %+v, want %+v", got, tc.targets)
				}
				if tc.existing == "" {
					if len(cfg.Vocabulary) != 0 {
						t.Errorf("fresh config vocabulary = %q, want empty", cfg.Vocabulary)
					}
					if endpoint, _, _ := cfg.ResolvedRemoteASR(); endpoint != "" {
						t.Errorf("fresh config has a remote ASR endpoint: %q", endpoint)
					}
					if cfg.PostProcess.Enabled || cfg.PostProcess.Endpoint != "https://openrouter.ai/api/v1/responses" {
						t.Errorf("fresh config cleanup = %t at %q, want disabled at the public OpenRouter endpoint", cfg.PostProcess.Enabled, cfg.PostProcess.Endpoint)
					}
				}
			})
		}
	})
	t.Run("runtime prerequisite", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "no-pactl")
		if out, err := f.run("", "cantrip"); err == nil || !strings.Contains(out, "pactl") {
			t.Fatalf("missing prerequisite: %v\n%s", err, out)
		}
		assertMissing(t, f.configPath())
	})
	t.Run("conflict changes nothing", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "conflict")
		before, err := os.ReadFile(f.hyprConfig())
		if err != nil {
			t.Fatal(err)
		}
		if out, err := f.run("yes\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "hotkey conflict") {
			t.Fatalf("conflicting first run: %v\n%s", err, out)
		}
		assertMissing(t, f.configPath())
		assertMissing(t, filepath.Join(f.home, "state"))
		if after, _ := os.ReadFile(f.hyprConfig()); string(after) != string(before) || strings.Contains(f.calls(t), "systemctl --user enable") {
			t.Fatalf("conflict changed user state:\n%s", f.calls(t))
		}
	})
	for _, variable := range []string{"XDG_STATE_HOME", "CANTRIP_CONFIG"} {
		t.Run("shell-only "+variable, func(t *testing.T) {
			f := installedLinuxSetup(t, bin, "desktop-bind")
			managerUnset := filepath.Join(f.home, "manager-unset")
			writeFile(t, managerUnset, variable+"\n", 0o600)
			configOverride := filepath.Join(f.home, "shell-config.toml")
			if variable == "CANTRIP_CONFIG" {
				f.extraEnv = []string{"CANTRIP_CONFIG=" + configOverride}
			}
			if out, err := f.run("", "cantrip"); err == nil || !strings.Contains(out, variable) || !strings.Contains(out, "user systemd") {
				t.Fatalf("mismatched paths: %v\n%s", err, out)
			}
			for _, path := range []string{f.configPath(), configOverride, f.luaPath(), filepath.Join(f.home, "state"), filepath.Join(f.home, ".local/state")} {
				assertMissing(t, path)
			}
			if calls := f.calls(t); strings.Contains(calls, "systemctl --user enable") || strings.Contains(calls, "systemctl --user restart") {
				t.Fatalf("path mismatch changed user services:\n%s", calls)
			}
			if err := os.Remove(managerUnset); err != nil {
				t.Fatal(err)
			}
			if out, err := f.run("no\n", "cantrip"); err != nil {
				t.Fatalf("retry with matching paths: %v\n%s", err, out)
			}
			if st := f.status(t); st.Kind != setup.Current || st.ActivationPending {
				t.Fatalf("retry did not finish setup: %+v", st)
			}
		})
	}
	t.Run("extra piped answers are not menu choices", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "desktop-bind")
		out, err := f.run(strings.Repeat("yes\n", 20), "cantrip", "setup")
		if err != nil || !strings.Contains(out, "is loaded") || strings.Contains(out, "Unknown setup selection") {
			t.Fatalf("piped first run: %v\n%s", err, out)
		}
	})
	t.Run("desktop accepts and verifies", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "desktop-bind")
		if out, err := f.run("yes\n", f.desktopCommand(t)...); err != nil || !strings.Contains(out, "is loaded") {
			t.Fatalf("desktop first run: %v\n%s", err, out)
		}
		if calls := f.calls(t); !strings.Contains(calls, "hyprctl reload\nhyprctl configerrors\nhyprctl -j binds\n") {
			t.Fatalf("did not verify the loaded binding after reloading:\n%s", calls)
		}
		if data, err := os.ReadFile(f.hyprConfig()); err != nil || !strings.Contains(string(data), f.dofile()) {
			t.Fatalf("no dofile added: %v\n%s", err, data)
		}
		if st := f.status(t); st.Kind != setup.Current || st.Outcomes["dofile"] != setup.Completed {
			t.Fatalf("setup not completed: %+v", st)
		}
	})
	t.Run("decline is sticky until explicit setup", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "desktop-bind")
		if out, err := f.run("", "cantrip"); err == nil || !strings.Contains(out, "cantrip setup") {
			t.Fatalf("EOF should leave the offer pending: %v\n%s", err, out)
		}
		if st := f.status(t); st.NextStep != "dofile" || st.Outcomes["dofile"] != "" {
			t.Fatalf("EOF was recorded as an answer: %+v", st)
		}
		lua, err := os.Stat(f.luaPath())
		if err != nil {
			t.Fatal(err)
		}
		if out, err := f.run("no\n", "cantrip"); err != nil || !strings.Contains(out, f.dofile()) {
			t.Fatalf("declined first run: %v\n%s", err, out)
		}
		if after, err := os.Stat(f.luaPath()); err != nil || !os.SameFile(lua, after) || after.ModTime() != lua.ModTime() {
			t.Fatalf("resume rewrote unchanged Lua: %v", err)
		}
		before := f.calls(t)
		for _, command := range [][]string{{"cantrip"}, f.desktopCommand(t)} {
			if out, err := f.run("yes\n", command...); err != nil || strings.Contains(out, "[y/N]") {
				t.Fatalf("decline should not be offered again: %v\n%s", err, out)
			}
		}
		if after := f.calls(t); after != before {
			t.Fatalf("relaunch repeated setup:\n%s", strings.TrimPrefix(after, before))
		}
		if out, err := f.run("dofile\nyes\nquit\n", "cantrip", "setup"); err != nil || !strings.Contains(out, "is loaded") {
			t.Fatalf("explicit setup should offer again: %v\n%s", err, out)
		}
		before = f.calls(t)
		out, err := f.run("", "cantrip", "setup")
		if err != nil || !strings.Contains(out, "✓") || !strings.Contains(out, "dofile") {
			t.Fatalf("completed setup should recheck: %v\n%s", err, out)
		}
		for call := range strings.SplitSeq(strings.TrimPrefix(f.calls(t), before), "\n") {
			if call == "" || strings.HasPrefix(call, "systemctl --user show ") || strings.HasPrefix(call, "systemctl --user is-") ||
				call == "hyprctl -j monitors" || call == "hyprctl -j binds" || strings.HasPrefix(call, "curl ") ||
				strings.HasPrefix(call, "systemd-run --user --quiet --collect --pipe --wait -- ") && strings.HasSuffix(call, " setup --linux-effect config") {
				continue
			}
			t.Errorf("completed setup ran an unexpected probe or effect: %s", call)
		}
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		defer writer.Close() // Deliberately keep stdin open with no input or EOF.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(f.prefix, "bin/cantrip"), "setup")
		cmd.Stdin, cmd.Dir, cmd.Env = reader, f.home, f.env()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("completed setup waited for input on a pipe: %v\n%s", err, out)
		}
	})
	t.Run("hotkey edit before accepting dofile", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "desktop-bind")
		if out, err := f.run("", "cantrip"); err == nil {
			t.Fatalf("setup did not stop at the prompt:\n%s", out)
		}
		if st := f.status(t); st.NextStep != "dofile" || st.Outcomes["hypr-lua"] != setup.Completed {
			t.Fatalf("wrong resume point: %+v", st)
		}
		cfg, err := os.ReadFile(f.configPath())
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(cfg), `hotkey = "CTRL + SPACE"`, `hotkey = "CTRL + RETURN"`, 1)
		if edited == string(cfg) {
			t.Fatal("fixture config is missing the original hotkey")
		}
		writeFile(t, f.configPath(), edited, 0o600)
		if out, err := f.run("yes\n", "cantrip"); err != nil || !strings.Contains(out, "CTRL + RETURN") {
			t.Fatalf("resume did not verify the new key: %v\n%s", err, out)
		}
		if st := f.status(t); st.Outcomes["dofile"] != setup.Completed || st.ActivationPending {
			t.Fatalf("setup did not finish: %+v", st)
		}
	})
	t.Run("failed model and failed activation can resume", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "bad-model")
		if out, err := f.run("", "cantrip"); err == nil || !strings.Contains(out, "cantrip setup") || !strings.Contains(out, "cantrip-asr.service") {
			t.Fatalf("failed model: %v\n%s", err, out)
		}
		if st := f.status(t); st.NextStep != "model" || st.CanRun {
			t.Fatalf("failed model marked complete: %+v", st)
		}
		if err := os.Remove(filepath.Join(f.home, "bad-model/.marker")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.home, "activation-fails/.marker"), "", 0o600)
		if out, err := f.run("no\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "cantrip setup") {
			t.Fatalf("failed activation: %v\n%s", err, out)
		}
		if st := f.status(t); st.Kind != setup.Current || !st.ActivationPending {
			t.Fatalf("version and pending activation were not preserved after the failure: %+v", st)
		}
		if err := os.Remove(filepath.Join(f.home, "activation-fails/.marker")); err != nil {
			t.Fatal(err)
		}
		before := f.calls(t)
		if out, err := f.run("", f.desktopCommand(t)...); err != nil {
			t.Fatalf("activation retry: %v\n%s", err, out)
		}
		retry := strings.TrimPrefix(f.calls(t), before)
		if !strings.Contains(retry, "restart cantrip-overlay.service cantrip.service") || strings.Contains(retry, "http://127.0.0.1:8786/health") {
			t.Fatalf("retry didn't resume at activation:\n%s", retry)
		}
	})
	t.Run("Omarchy lifecycle preserves data", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "omarchy")
		if out, err := f.run("yes\n", "cantrip", "setup"); err != nil {
			t.Fatalf("Omarchy setup: %v\n%s", err, out)
		}
		plugin := filepath.Join(f.home, ".config/omarchy/plugins/idlehands.cantrip")
		if link, err := os.Readlink(plugin); err != nil || link != filepath.Join(f.prefix, "share/cantrip/omarchy-plugin") {
			t.Fatalf("plugin link: %s, %v", link, err)
		}
		if _, err := os.Stat(filepath.Join(f.home, "bar-widget")); err != nil {
			t.Fatalf("missing offered widget: %v", err)
		}
		busy := filepath.Join(f.home, "dictating/.marker")
		writeFile(t, busy, "", 0o600)
		before := f.calls(t)
		if out, err := f.run("", "cantrip", "restart"); err == nil || !strings.Contains(out, "listening") {
			t.Fatalf("restart while recording: %v\n%s", err, out)
		}
		if after := f.calls(t); strings.Contains(strings.TrimPrefix(after, before), "restart") {
			t.Fatalf("restarted while recording:\n%s", after)
		}
		if err := os.Remove(busy); err != nil {
			t.Fatal(err)
		}
		before = f.calls(t)
		if out, err := f.run("", "cantrip", "restart"); err != nil {
			t.Fatalf("idle restart: %v\n%s", err, out)
		}
		restarted := strings.TrimPrefix(f.calls(t), before)
		if units, bar := strings.LastIndex(restarted, "systemctl --user restart"), strings.Index(restarted, "omarchy-restart-shell"); units < 0 || bar <= units {
			t.Fatalf("expected user units, then bar:\n%s", restarted)
		}
		// A package upgrade replaces unit files; a restart without a reload keeps the old ones.
		if reload, units := strings.Index(restarted, "systemctl --user daemon-reload"), strings.Index(restarted, "systemctl --user restart"); reload < 0 || units < reload {
			t.Fatalf("restarted user units without reloading them first:\n%s", restarted)
		}
		cfg, err := os.ReadFile(f.configPath())
		if err != nil {
			t.Fatal(err)
		}
		recording := filepath.Join(f.home, "state/cantrip/failed/pending.wav")
		writeFile(t, recording, "keep", 0o600)
		if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil || !strings.Contains(out, f.dofile()) {
			t.Fatalf("remove: %v\n%s", err, out)
		}
		for _, path := range []string{plugin, f.luaPath(), filepath.Join(f.home, "bar-widget"), filepath.Join(f.home, "daemon-running")} {
			assertMissing(t, path)
		}
		if !strings.Contains(f.calls(t), "disable --now") || f.status(t).Kind != setup.NotStarted {
			t.Fatalf("user units or setup state not removed:\n%s", f.calls(t))
		}
		for path, want := range map[string]string{f.configPath(): string(cfg), recording: "keep"} {
			if data, err := os.ReadFile(path); err != nil || string(data) != want {
				t.Fatalf("remove changed %s: %v", path, err)
			}
		}
	})
	t.Run("removal leaves Lua untouched by partial setup", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "bad-model")
		const before = "-- user Lua\n"
		writeFile(t, f.luaPath(), before, 0o600)
		if out, err := f.run("", "cantrip"); err == nil {
			t.Fatalf("model failure did not stop setup:\n%s", out)
		}
		if st := f.status(t); st.NextStep != "model" {
			t.Fatalf("wrong resume point: %+v", st)
		}
		if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil {
			t.Fatalf("remove: %v\n%s", err, out)
		}
		if data, err := os.ReadFile(f.luaPath()); err != nil || string(data) != before {
			t.Fatalf("changed preexisting Lua: %v\n%s", err, data)
		}
	})
	t.Run("removal uses the Lua path setup managed", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "desktop-bind")
		if out, err := f.run("yes\n", "cantrip"); err != nil {
			t.Fatalf("setup: %v\n%s", err, out)
		}
		redirect := filepath.Join(f.home, "untouched.lua")
		const before = "-- user Lua\n"
		writeFile(t, redirect, before, 0o600)
		f.extraEnv = []string{"CANTRIP_HYPR_LUA=" + redirect}
		if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil || !strings.Contains(out, f.dofile()) {
			t.Fatalf("remove: %v\n%s", err, out)
		}
		assertMissing(t, f.luaPath())
		if data, err := os.ReadFile(redirect); err != nil || string(data) != before {
			t.Fatalf("changed redirected Lua: %v\n%s", err, data)
		}
	})
	t.Run("removal leaves a preexisting bar widget", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "omarchy")
		widget := filepath.Join(f.home, "bar-widget")
		writeFile(t, widget, "existing", 0o600)
		if out, err := f.run("", "cantrip", "setup"); err != nil {
			t.Fatalf("setup: %v\n%s", err, out)
		}
		if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil {
			t.Fatalf("remove: %v\n%s", err, out)
		}
		if data, err := os.ReadFile(widget); err != nil || string(data) != "existing" {
			t.Fatalf("removed existing widget: %v", err)
		}
	})
}

func TestInstalledLinuxChecklistRepairsOnlySelectedRow(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("yes\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	plugin := filepath.Join(f.home, ".config/omarchy/plugins/idlehands.cantrip")
	enabled := filepath.Join(f.home, "cantrip-overlay.service.enabled")
	for _, path := range []string{plugin, enabled} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	before := f.calls(t)
	out, err := f.run("6\nquit\n", "cantrip", "setup")
	if err != nil || !strings.Contains(out, "[units] — blocked") || !strings.Contains(out, "[plugin] — verified") {
		t.Fatalf("plugin repair: %v\n%s", err, out)
	}
	assertMissing(t, enabled)
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	if st := f.status(t); st.ActivationPending {
		t.Fatalf("plugin repair set activation pending: %+v", st)
	}
	if out, err := f.run("units\nquit\n", "cantrip", "setup"); err != nil || !strings.Contains(out, "[activation] — pending") {
		t.Fatalf("unit repair: %v\n%s", err, out)
	}
	if st := f.status(t); !st.ActivationPending {
		t.Fatalf("quit cleared pending activation: %+v", st)
	}
	if out, err := f.run("plugin\nquit\n", "cantrip", "setup"); err != nil || !f.status(t).ActivationPending {
		t.Fatalf("unrelated repair cleared activation: %v\n%s", err, out)
	}
	if out, err := f.run("", "cantrip", "setup"); err != nil || !f.status(t).ActivationPending {
		t.Fatalf("EOF cleared activation: %v\n%s", err, out)
	}
	script := filepath.Join(f.prefix, "lib/cantrip/linux.sh")
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, script, "#!/usr/bin/env bash\nexit 0\n", 0o755)
	if out, err := f.run("", "cantrip", "setup"); err != nil || !f.status(t).ActivationPending {
		t.Fatalf("shell success without an acknowledgement cleared activation: %v\n%s", err, out)
	}
	writeFile(t, script, string(body), 0o755)
	backup := f.luaPath() + ".saved"
	if err := os.Rename(f.luaPath(), backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(backup, f.luaPath()); err != nil {
		t.Fatal(err)
	}
	before = f.calls(t)
	if out, err := f.run("activation\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "move the conflicting file aside") || !f.status(t).ActivationPending {
		t.Fatalf("activation used a substituted Lua path or cleared its pending receipt: %v\n%s", err, out)
	}
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	if err := os.Remove(f.luaPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, f.luaPath()); err != nil {
		t.Fatal(err)
	}
	before = f.calls(t)
	if out, err := f.run("activation\nquit\n", "cantrip", "setup"); err != nil || f.status(t).ActivationPending {
		t.Fatalf("verified activation did not settle: %v\n%s", err, out)
	}
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
}

func TestInstalledLinuxChecklistBlocksUnsafeRepairs(t *testing.T) {
	for _, reason := range []string{"missing session", "busy daemon", "foreign unit", "personal Lua", "symlink Lua"} {
		t.Run(reason, func(t *testing.T) {
			f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
			if out, err := f.run("yes\n", "cantrip"); err != nil {
				t.Fatalf("first run: %v\n%s", err, out)
			}
			row, remedy := "units", ""
			if reason == "missing session" || reason == "busy daemon" {
				if err := os.Remove(filepath.Join(f.home, "cantrip-overlay.service.enabled")); err != nil {
					t.Fatal(err)
				}
			}
			switch reason {
			case "missing session":
				if err := os.Remove(filepath.Join(f.runtimeDir, "wayland-test")); err != nil {
					t.Fatal(err)
				}
				remedy = "no Hyprland Wayland session"
			case "busy daemon":
				writeFile(t, filepath.Join(f.home, "dictating/.marker"), "", 0o600)
				remedy = "listening"
			case "foreign unit":
				unit := filepath.Join(f.home, ".config/systemd/user/cantrip.service")
				if err := os.Remove(unit); err != nil {
					t.Fatal(err)
				}
				foreign := filepath.Join(f.home, "foreign.service")
				writeFile(t, foreign, "foreign", 0o600)
				if err := os.Symlink(foreign, unit); err != nil {
					t.Fatal(err)
				}
				remedy = "not loaded from"
			case "personal Lua", "symlink Lua":
				row, remedy = "hypr-lua", "move the conflicting file aside"
				if reason == "symlink Lua" {
					if err := os.Remove(f.luaPath()); err != nil {
						t.Fatal(err)
					}
					target := filepath.Join(f.home, "personal.lua")
					writeFile(t, target, "-- personal\n", 0o600)
					if err := os.Symlink(target, f.luaPath()); err != nil {
						t.Fatal(err)
					}
				} else {
					writeFile(t, f.luaPath(), "-- personal\n", 0o600)
				}
			}
			before := f.calls(t)
			out, err := f.run(row+"\n", "cantrip", "setup")
			if err == nil || !strings.Contains(out, remedy) {
				t.Fatalf("unsafe repair: %v\n%s", err, out)
			}
			if row == "hypr-lua" {
				for _, args := range [][]string{{"config", "set", "hotkey", "CTRL + RETURN"}, {"restart"}, {"setup", "--remove"}} {
					if out, err := f.run("", append([]string{"cantrip"}, args...)...); err == nil || !strings.Contains(out, remedy) {
						t.Fatalf("%v did not refuse personal Lua: %v\n%s", args, err, out)
					}
				}
				if body, err := os.ReadFile(f.luaPath()); err != nil || string(body) != "-- personal\n" {
					t.Fatalf("changed personal Lua: %v\n%s", err, body)
				}
				if reason == "symlink Lua" {
					if _, err := os.Readlink(f.luaPath()); err != nil {
						t.Fatalf("changed Lua symlink: %v", err)
					}
				}
			}
			assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
		})
	}
}

func TestInstalledLinuxLuaRepairWithoutReceiptChecksManagedConflict(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("yes\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	owner := filepath.Join(f.home, "state/cantrip/setup-hypr-lua")
	for _, path := range []string{f.luaPath(), owner} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	f.manualHyprReload(t) // The include remains, but no generated toggle is loaded.
	manual := filepath.Join(f.home, "manual-chord/.marker")
	writeFile(t, manual, "SPACE\n", 0o600)
	before, calls := f.status(t), f.calls(t)
	if out, err := f.run("hypr-lua\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "hotkey conflict") {
		t.Errorf("managed Lua repair did not refuse the conflict: %v\n%s", err, out)
	}
	if st := f.status(t); st.ActivationPending != before.ActivationPending || st.ActivationLua != before.ActivationLua || st.ActivationRepair != before.ActivationRepair {
		t.Errorf("refused Lua repair changed pending activation: before %+v, after %+v", before, st)
	}
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), calls))
	assertMissing(t, f.luaPath())
	assertMissing(t, owner)

	if err := os.Remove(manual); err != nil {
		t.Fatal(err)
	}
	if out, err := f.run("hypr-lua\n", "cantrip", "setup"); err != nil || !f.status(t).ActivationPending {
		t.Fatalf("Lua repair after conflict removal: %v\n%s", err, out)
	}
	if target, err := os.Readlink(owner); err != nil || target != f.luaPath() {
		t.Fatalf("Lua repair did not restore the receipt: %q, %v", target, err)
	}
	if out, err := f.run("activation\n", "cantrip", "setup"); err != nil || f.status(t).ActivationPending {
		t.Fatalf("activate repaired Lua: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(f.home, "binding-loaded")); err != nil || strings.TrimSpace(string(got)) != "SPACE" {
		t.Fatalf("repaired shortcut was not loaded: %q, %v", got, err)
	}
}

func TestInstalledLinuxSetupDoesNotAdoptInterruptedWidget(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "omarchy")
	interrupt := filepath.Join(f.home, "interrupt-bar/.marker")
	writeFile(t, interrupt, "", 0o600)
	if out, err := f.run("yes\n", "cantrip"); err == nil {
		t.Fatalf("setup did not get interrupted after adding the widget:\n%s", out)
	}
	if st := f.status(t); st.NextStep != "bar" || st.Outcomes["bar"] != "" {
		t.Fatalf("interrupted widget became an ownership receipt: %+v", st)
	}
	if err := os.Remove(interrupt); err != nil {
		t.Fatal(err)
	}
	before := f.calls(t)
	if out, err := f.run("continue\nquit\n", "cantrip", "setup"); err != nil || !strings.Contains(out, "ownership is ambiguous") {
		t.Fatalf("resume did not identify the ambiguous widget: %v\n%s", err, out)
	}
	if st := f.status(t); st.Outcomes["bar"] == setup.Completed {
		t.Fatalf("ambiguous widget was adopted: %+v", st)
	}
	if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(f.home, "bar-widget")); err != nil {
		t.Fatalf("ambiguous widget was removed: %v", err)
	}
	if calls := strings.TrimPrefix(f.calls(t), before); strings.Contains(calls, "omarchy bar put") || strings.Contains(calls, "omarchy plugin disable") {
		t.Fatalf("resume or removal touched ambiguous widget:\n%s", calls)
	}
}

func TestInstalledLinuxSetupDoesNotRemoveAmbiguousWidgetRepair(t *testing.T) {
	bin := buildTestBin(t)
	for name, answer := range map[string]string{"previously owned": "yes", "previously declined": "no"} {
		t.Run(name, func(t *testing.T) {
			f := installedLinuxSetup(t, bin, "omarchy")
			if out, err := f.run(answer+"\n", "cantrip"); err != nil {
				t.Fatalf("first run: %v\n%s", err, out)
			}
			widget := filepath.Join(f.home, "bar-widget")
			if err := os.Remove(widget); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			interrupt := filepath.Join(f.home, "interrupt-bar/.marker")
			writeFile(t, interrupt, "", 0o600)
			if out, err := f.run("bar\nyes\n", "cantrip", "setup"); err == nil {
				t.Fatalf("repair did not get interrupted:\n%s", out)
			}
			if err := os.Remove(interrupt); err != nil {
				t.Fatal(err)
			}
			if out, err := f.run("", "cantrip", "setup"); err != nil || !strings.Contains(out, "ownership is ambiguous") {
				t.Fatalf("checklist did not identify the ambiguous repair: %v\n%s", err, out)
			}
			before := f.calls(t)
			if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil {
				t.Fatalf("remove: %v\n%s", err, out)
			}
			if _, err := os.Stat(widget); err != nil || strings.Contains(strings.TrimPrefix(f.calls(t), before), "omarchy plugin disable") {
				t.Fatalf("previous ownership receipt removed a widget with ambiguous new ownership: %v", err)
			}
		})
	}
}

func TestInstalledLinuxSetupReoffersOnlySelectedDecline(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "omarchy")
	writeFile(t, filepath.Join(f.home, "desktop-bind/.marker"), "", 0o600)
	if out, err := f.run("no\nno\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	if st := f.status(t); st.Outcomes["dofile"] != setup.Declined || st.Outcomes["bar"] != setup.Declined {
		t.Fatalf("choices did not stay declined: %+v", st)
	}
	before := f.calls(t)
	out, err := f.run("dofile\nyes\nquit\n", "cantrip", "setup")
	if err != nil || strings.Contains(out, "Put Cantrip on the Omarchy bar?") {
		t.Fatalf("reconsidering dofile changed the bar prompt: %v\n%s", err, out)
	}
	if st := f.status(t); st.Outcomes["dofile"] != setup.Completed || st.Outcomes["bar"] != setup.Declined {
		t.Fatalf("reconsidering dofile changed unrelated choices: %+v", st)
	}
	if strings.Contains(strings.TrimPrefix(f.calls(t), before), "omarchy bar put") {
		t.Fatal("reconsidering dofile changed the bar")
	}
}

func TestInstalledLinuxRemovalRetriesFailedUnitOwnershipLookup(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("yes\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	fail := filepath.Join(f.home, "fail-fragment-once/.marker")
	writeFile(t, fail, "", 0o600)
	before := f.calls(t)
	if out, err := f.run("", "cantrip", "setup", "--remove"); err == nil || !strings.Contains(out, "cantrip-overlay.service") {
		t.Fatalf("failed ownership lookup did not block removal: %v\n%s", err, out)
	}
	assertMissing(t, fail)
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	paths := []string{f.luaPath(), filepath.Join(f.home, ".config/omarchy/plugins/idlehands.cantrip"), filepath.Join(f.home, "state/cantrip/cli")}
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if st := f.status(t); st.Kind != setup.Current {
		t.Fatalf("failed removal changed the receipt: %+v", st)
	}
	if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil {
		t.Fatalf("retry removal: %v\n%s", err, out)
	}
	for _, path := range paths {
		assertMissing(t, path)
	}
	if f.status(t).Kind != setup.NotStarted || !strings.Contains(f.calls(t), "disable --now") {
		t.Fatal("retry did not finish removal")
	}
}

func TestInstalledLinuxDofileRepairResumesAcceptedIntent(t *testing.T) {
	bin := buildTestBin(t)
	for _, interruption := range []string{"before append", "reload failure"} {
		t.Run(interruption, func(t *testing.T) {
			f := installedLinuxSetup(t, bin, "desktop-bind")
			if out, err := f.run("no\n", "cantrip"); err != nil {
				t.Fatalf("first run: %v\n%s", err, out)
			}
			marker := "fail-reload"
			if interruption == "before append" {
				marker = "interrupt-append"
				clock := filepath.Join(f.tools, "clock.bash")
				body, err := os.ReadFile(clock)
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, clock, string(body)+`
if [[ ${1:-} == session-setup ]]; then
  grep() {
    if [[ $* == '-Fxq -- dofile('* && -f $HOME/interrupt-append/.marker ]] &&
      "$cli" setup --status --json | jq -e 'has("dofile_pending")' >/dev/null; then
      kill -TERM "$$"
    fi
    command grep "$@"
  }
fi
`, 0o644)
			}
			fault := filepath.Join(f.home, marker, ".marker")
			writeFile(t, fault, "", 0o600)
			if out, err := f.run("dofile\nyes\n", "cantrip", "setup"); err == nil {
				t.Fatalf("expected dofile repair to stop:\n%s", out)
			}
			if st := f.status(t); st.DofilePending == "" || !st.ActivationPending || st.Outcomes["dofile"] != setup.Declined {
				t.Fatalf("accepted intent was not checkpointed separately from completion: %+v", st)
			}
			if body, err := os.ReadFile(f.hyprConfig()); err != nil || strings.Contains(string(body), f.dofile()) != (interruption == "reload failure") {
				t.Fatalf("unexpected interruption point: %v\n%s", err, body)
			}
			if err := os.Remove(fault); err != nil {
				t.Fatal(err)
			}
			if out, err := f.run("", "cantrip", "setup"); err != nil || !strings.Contains(out, "[dofile] — pending") {
				t.Fatalf("accepted intent hidden by previous decline: %v\n%s", err, out)
			}
			before := f.calls(t)
			if out, err := f.run("", "cantrip"); err != nil || strings.Contains(out, "[y/N]") {
				t.Fatalf("ordinary resume did not finish accepted work: %v\n%s", err, out)
			}
			if st := f.status(t); st.DofilePending != "" || st.ActivationPending || st.Outcomes["dofile"] != setup.Completed {
				t.Fatalf("verified resume did not settle dofile and activation: %+v", st)
			}
			if body, err := os.ReadFile(f.hyprConfig()); err != nil || strings.Count(string(body), f.dofile()) != 1 {
				t.Fatalf("resume omitted or duplicated the dofile: %v\n%s", err, body)
			}
			if calls := strings.TrimPrefix(f.calls(t), before); !strings.Contains(calls, "hyprctl reload") || strings.Contains(calls, "systemctl --user restart") {
				t.Fatalf("resume skipped reload or repeated service installation:\n%s", calls)
			}
		})
	}
}

func TestInstalledLinuxDofileRepairAcceptsManualAlternateInclude(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("no\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	writeFile(t, f.configPath(), "hotkey = 'CTRL + RETURN'\n[asr]\nmode = 'local'\n", 0o600)
	if out, err := f.run("hypr-lua\nquit\n", "cantrip", "setup"); err != nil || !f.status(t).ActivationLua {
		t.Fatalf("could not stage separate Lua activation: %v\n%s", err, out)
	}
	const userLua = "-- user config\n"
	target := filepath.Join(f.home, "user.lua")
	writeFile(t, target, userLua, 0o600)
	if err := os.Remove(f.hyprConfig()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.hyprConfig()); err != nil {
		t.Fatal(err)
	}
	if out, err := f.run("dofile\nyes\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "cannot edit") || f.status(t).DofilePending == "" {
		t.Fatalf("unsafe append did not retain accepted consent: %v\n%s", err, out)
	}
	writeFile(t, filepath.Join(f.home, "active-hyprland.lua"), f.dofile()+"\n", 0o600)
	f.manualHyprReload(t)
	before := f.calls(t)
	if out, err := f.run("dofile\nquit\n", "cantrip", "setup"); err != nil || strings.Contains(out, "[y/N]") {
		t.Fatalf("pending repair did not accept the active alternate include: %v\n%s", err, out)
	}
	if st := f.status(t); st.DofilePending != "" || st.Outcomes["dofile"] != setup.Completed || !st.ActivationPending || !st.ActivationLua {
		t.Fatalf("manual reconciliation did not settle only the dofile intent: %+v", st)
	}
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	if link, err := os.Readlink(f.hyprConfig()); err != nil || link != target {
		t.Fatalf("changed the default config link: %q, %v", link, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != userLua {
		t.Fatalf("modified the default config target: %q, %v", got, err)
	}
	if out, err := f.run("", "cantrip"); err != nil || f.status(t).ActivationPending {
		t.Fatalf("remaining activation could not resume: %v\n%s", err, out)
	}
}

func TestInstalledLinuxActivationVerifiesDisabledManagedHotkey(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("yes\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	writeFile(t, f.configPath(), "hotkey = 'none'\n[asr]\nmode = 'local'\n", 0o600)
	if out, err := f.run("hypr-lua\nquit\n", "cantrip", "setup"); err != nil || !f.status(t).ActivationPending {
		t.Fatalf("Lua repair did not stage activation: %v\n%s", err, out)
	}
	fault := filepath.Join(f.home, "retain-binding/.marker")
	writeFile(t, fault, "", 0o600)
	if out, err := f.run("activation\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "still-loaded") || !f.status(t).ActivationPending {
		t.Fatalf("activation acknowledged an old shortcut after reload: %v\n%s", err, out)
	}
	if err := os.Remove(fault); err != nil {
		t.Fatal(err)
	}
	fault = filepath.Join(f.home, "fail-reload/.marker")
	writeFile(t, fault, "", 0o600)
	for attempt := 1; attempt <= 2; attempt++ {
		before := f.calls(t)
		if out, err := f.run("activation\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "reload not verified") || !f.status(t).ActivationLua {
			t.Fatalf("attempt %d acknowledged an unsuccessful reload: %v\n%s", attempt, err, out)
		}
		assertMissing(t, filepath.Join(f.home, "binding-loaded"))
		if calls := strings.TrimPrefix(f.calls(t), before); !strings.Contains(calls, "hyprctl reload") {
			t.Fatalf("attempt %d skipped reload:\n%s", attempt, calls)
		}
	}
	if err := os.Remove(fault); err != nil {
		t.Fatal(err)
	}
	before := f.calls(t)
	if out, err := f.run("activation\nquit\n", "cantrip", "setup"); err != nil || f.status(t).ActivationPending {
		t.Fatalf("activation retry: %v\n%s", err, out)
	}
	if calls := strings.TrimPrefix(f.calls(t), before); !strings.Contains(calls, "hyprctl reload\nhyprctl configerrors\nhyprctl -j binds") || strings.Contains(calls, "systemctl --user restart") {
		t.Fatalf("disable did not verify the compositor reload without restarting services:\n%s", calls)
	}
}

func TestInstalledLinuxChecklistRecoversFailedLiveDisable(t *testing.T) {
	bin := buildTestBin(t)
	for _, first := range []string{"hypr-lua", "activation"} {
		t.Run(first, func(t *testing.T) {
			f := installedLinuxSetup(t, bin, "desktop-bind")
			if out, err := f.run("yes\n", "cantrip"); err != nil {
				t.Fatalf("first run: %v\n%s", err, out)
			}
			fault := filepath.Join(f.home, "retain-binding/.marker")
			writeFile(t, fault, "", 0o600)
			if out, err := f.run("", "cantrip", "config", "set", "hotkey", "none"); err == nil || !strings.Contains(out, "still-loaded") || f.status(t).ActivationPending {
				t.Fatalf("expected failed live disable without setup receipt: %v\n%s", err, out)
			}
			before := f.calls(t)
			if out, err := f.run("", "cantrip", "setup"); err != nil || !strings.Contains(out, "[hypr-lua] — pending") || !strings.Contains(out, "[activation] — pending") {
				t.Fatalf("checklist did not show unfinished live activation: %v\n%s", err, out)
			}
			assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
			if first == "hypr-lua" {
				if out, err := f.run("hypr-lua\nquit\n", "cantrip", "setup"); err != nil || !f.status(t).ActivationLua {
					t.Fatalf("targeted Lua repair did not stage activation: %v\n%s", err, out)
				}
				assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
			}
			if out, err := f.run("activation\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "still-loaded") || !f.status(t).ActivationPending {
				t.Fatalf("activation acknowledged a still-loaded hotkey: %v\n%s", err, out)
			}
			if err := os.Remove(fault); err != nil {
				t.Fatal(err)
			}
			before = f.calls(t)
			if out, err := f.run("activation\nquit\n", "cantrip", "setup"); err != nil || f.status(t).ActivationPending || !strings.Contains(out, "[hypr-lua] — verified") {
				t.Fatalf("checklist did not recover live disable: %v\n%s", err, out)
			}
			if got, err := os.ReadFile(filepath.Join(f.home, "binding-loaded")); err != nil || len(got) != 0 {
				t.Fatalf("previous shortcut still loaded: %q, %v", got, err)
			}
			if calls := strings.TrimPrefix(f.calls(t), before); !strings.Contains(calls, "hyprctl reload") || strings.Contains(calls, "systemctl --user restart") {
				t.Fatalf("recovery did not reload only the compositor:\n%s", calls)
			}
		})
	}
}

func TestInstalledLinuxConfigSaveRespectsUnmanagedBindingAndRetriesManagedFailure(t *testing.T) {
	bin := buildTestBin(t)
	t.Run("declined dofile", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "desktop-bind")
		if out, err := f.run("no\n", "cantrip"); err != nil {
			t.Fatalf("first run: %v\n%s", err, out)
		}
		before := f.calls(t)
		if out, err := f.run("", "cantrip", "config", "set", "glow_style", "notch"); err != nil {
			t.Fatalf("unrelated glow style save: %v\n%s", err, out)
		}
		assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	})
	t.Run("failed rebind loses old binding", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "desktop-bind")
		if out, err := f.run("yes\n", "cantrip"); err != nil {
			t.Fatalf("first run: %v\n%s", err, out)
		}
		failure := filepath.Join(f.home, "fail-reload/.marker")
		writeFile(t, failure, "", 0o600)
		if out, err := f.run("", "cantrip", "config", "set", "hotkey", "CTRL + RETURN"); err == nil || !strings.Contains(out, "not active") {
			t.Fatalf("failed rebind reported an active shortcut: %v\n%s", err, out)
		}
		if err := os.Remove(failure); err != nil {
			t.Fatal(err)
		}
		before := f.calls(t)
		if out, err := f.run("", "cantrip", "config", "set", "glow_style", "notch"); err != nil {
			t.Fatalf("failed managed rebind was not retryable: %v\n%s", err, out)
		}
		if binding, err := os.ReadFile(filepath.Join(f.home, "binding-loaded")); err != nil || strings.TrimSpace(string(binding)) != "RETURN" || !strings.Contains(strings.TrimPrefix(f.calls(t), before), "hyprctl reload") {
			t.Fatalf("retry did not activate the new chord: %q, %v", binding, err)
		}
		before = f.calls(t)
		if out, err := f.run("", "cantrip", "config", "set", "glow_style", "orbit"); err != nil {
			t.Fatalf("save after recovery: %v\n%s", err, out)
		}
		assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	})
}

func TestInstalledLinuxDaemonActivatesDeferredCLIHotkey(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("no\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	// The alternate include has neither a setup receipt nor a matching default dofile.
	writeFile(t, filepath.Join(f.home, "active-hyprland.lua"), f.dofile()+"\n", 0o600)
	f.manualHyprReload(t)
	sock := filepath.Join(f.runtimeDir, "watch.sock")
	startPreparedTestDaemon(t, filepath.Join(f.prefix, "bin/cantrip"), sock, append(f.env(), "CANTRIP_SOCK="+sock), "status")
	f.extraEnv = []string{"CANTRIP_SOCK=" + sock, "HYPRLAND_INSTANCE_SIGNATURE="}
	before := f.calls(t)
	if out, err := f.run("", "cantrip", "config", "set", "hotkey", "CTRL + RETURN"); err != nil {
		t.Fatalf("write shortcut outside Hyprland: %v\n%s", err, out)
	}
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if got, err := os.ReadFile(filepath.Join(f.home, "binding-loaded")); err == nil && strings.TrimSpace(string(got)) == "RETURN" {
			if !strings.Contains(strings.TrimPrefix(f.calls(t), before), "hyprctl reload") {
				t.Fatal("the deferred chord appeared without a compositor reload")
			}
			return
		}
	}
	t.Fatalf("in-session daemon did not activate the already-written chord:\n%s", strings.TrimPrefix(f.calls(t), before))
}

func TestInstalledLinuxDeferredDisableAtStartupAndChecklist(t *testing.T) {
	bin := buildTestBin(t)
	for _, action := range []string{"startup", "activation", "hypr-lua"} {
		for _, managed := range []bool{true, false} {
			name := action + " opt-out"
			if managed {
				name = action + " managed"
			}
			t.Run(name, func(t *testing.T) {
				f := installedLinuxSetup(t, bin, "desktop-bind")
				if out, err := f.run("no\n", "cantrip"); err != nil {
					t.Fatalf("first run: %v\n%s", err, out)
				}
				if managed {
					writeFile(t, filepath.Join(f.home, "active-hyprland.lua"), f.dofile()+"\n", 0o600)
					f.manualHyprReload(t)
				}
				first := f.calls(t)
				f.extraEnv = []string{"HYPRLAND_INSTANCE_SIGNATURE="}
				if out, err := f.run("", "cantrip", "config", "set", "hotkey", "none"); err != nil {
					t.Fatalf("disable the shortcut outside Hyprland: %v\n%s", err, out)
				}
				f.extraEnv = nil
				out, err := f.run("", "cantrip", "setup")
				if err != nil || strings.Contains(out, "[hypr-lua] — pending") != managed || strings.Contains(out, "[activation] — pending") != managed {
					t.Fatalf("checklist did not distinguish pending activation from opt-out: %v\n%s", err, out)
				}
				assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), first))
				before := f.calls(t)
				switch action {
				case "startup":
					sock := filepath.Join(f.runtimeDir, "restart.sock")
					f.extraEnv = []string{"CANTRIP_SOCK=" + sock}
					lock, err := platform.AcquireDaemonLock(sock)
					if err != nil {
						t.Fatal(err)
					}
					out, err := f.run("", "cantrip", "serve")
					lock.Close()
					if err == nil {
						t.Fatalf("a second daemon started: %s", out)
					}
					if managed {
						t.Run("without session", func(t *testing.T) {
							env := append(f.env(), f.extraEnv...)
							startPreparedTestDaemon(t, filepath.Join(f.prefix, "bin/cantrip"), sock, append(env, "HYPRLAND_INSTANCE_SIGNATURE="), "status")
							if reply, err := daemon.SendCommand(sock, "status"); err != nil || reply.State == nil || !strings.Contains(reply.State.LastError, "reload is pending") {
								t.Fatalf("startup without a session did not report pending activation: %+v, %v", reply, err)
							}
						})
					}
					assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
					startPreparedTestDaemon(t, filepath.Join(f.prefix, "bin/cantrip"), sock, append(f.env(), f.extraEnv...), "status")
					if reply, err := daemon.SendCommand(sock, "status"); err != nil || reply.State == nil || reply.State.Hotkey != "none" || reply.State.LastError != "" {
						t.Fatalf("daemon startup did not settle the binding: %+v, %v", reply, err)
					}
				case "hypr-lua":
					if out, err := f.run("hypr-lua\nquit\n", "cantrip", "setup"); err != nil || f.status(t).ActivationLua != managed {
						t.Fatalf("Lua repair did not stage only managed activation: %v\n%s", err, out)
					}
					assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
					fallthrough
				case "activation":
					if out, err := f.run("activation\nquit\n", "cantrip", "setup"); err != nil || f.status(t).ActivationPending || !strings.Contains(out, "[hypr-lua] — verified") {
						t.Fatalf("targeted activation did not settle: %v\n%s", err, out)
					}
				}
				calls := strings.TrimPrefix(f.calls(t), before)
				if strings.Contains(calls, "hyprctl reload") != managed ||
					(managed && !strings.Contains(calls, "hyprctl reload\nhyprctl configerrors\nhyprctl -j binds")) || strings.Contains(calls, "systemctl --user restart") {
					t.Fatalf("expected only managed activation to reload Hyprland:\n%s", calls)
				}
				if got, err := os.ReadFile(filepath.Join(f.home, "binding-loaded")); managed && (err != nil || len(got) != 0) {
					t.Fatalf("old shortcut survived activation: %q, %v", got, err)
				}
				if action == "activation" && managed {
					if out, err := f.run("", "cantrip", "config", "set", "hotkey", "CTRL + SPACE"); err != nil {
						t.Fatalf("re-enable the alternate shortcut: %v\n%s", err, out)
					}
					if err := os.Remove(filepath.Join(f.home, "active-hyprland.lua")); err != nil {
						t.Fatal(err)
					}
					f.manualHyprReload(t)
					manual := filepath.Join(f.home, "manual-chord/.marker")
					writeFile(t, manual, "SPACE\n", 0o600)
					before = f.calls(t)
					if out, err := f.run("dofile\nno\n", "cantrip", "setup"); err != nil || f.status(t).Outcomes["dofile"] != setup.Declined {
						t.Fatalf("decline dofile again after removing the alternate include: %v\n%s", err, out)
					}
					writeFile(t, manual, "RETURN\n", 0o600)
					for _, edit := range [][2]string{{"hotkey", "CTRL + RETURN"}, {"glow_style", "notch"}, {"glow_style", "orbit"}} {
						if out, err := f.run("", "cantrip", "config", "set", edit[0], edit[1]); err != nil {
							t.Fatalf("save %v after opting out again: %v\n%s", edit, err, out)
						}
					}
					assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
				}
			})
		}
	}
}

func TestInstalledLinuxDeferredShortcutWithOccupiedChord(t *testing.T) {
	bin := buildTestBin(t)
	for _, name := range []string{"opt-out", "managed"} {
		t.Run(name, func(t *testing.T) {
			f := installedLinuxSetup(t, bin, "desktop-bind")
			if out, err := f.run("no\n", "cantrip"); err != nil {
				t.Fatalf("first run: %v\n%s", err, out)
			}
			if name == "managed" {
				writeFile(t, filepath.Join(f.home, "active-hyprland.lua"), f.dofile()+"\n", 0o600)
				f.manualHyprReload(t)
			}
			// The manual RETURN bind is listed before the old generated SPACE bind.
			manual := filepath.Join(f.home, "manual-chord/.marker")
			writeFile(t, manual, "RETURN\n", 0o600)
			f.extraEnv = []string{"HYPRLAND_INSTANCE_SIGNATURE="}
			if out, err := f.run("", "cantrip", "config", "set", "hotkey", "CTRL + RETURN"); err != nil {
				t.Fatalf("save chord outside the session: %v\n%s", err, out)
			}
			f.extraEnv = nil
			before := f.calls(t)
			if name == "opt-out" {
				if out, err := f.run("hypr-lua\nactivation\nquit\n", "cantrip", "setup"); err != nil || !strings.Contains(out, "[hypr-lua] — verified") || !strings.Contains(out, "[activation] — verified") {
					t.Fatalf("manual chord blocked targeted checks: %v\n%s", err, out)
				}
			}
			for _, style := range []string{"notch", "orbit"} {
				out, err := f.run("", "cantrip", "config", "set", "glow_style", style)
				if name == "managed" {
					if err == nil || !strings.Contains(out, "hotkey conflict") {
						t.Fatalf("managed shortcut ignored a chord conflict: %v\n%s", err, out)
					}
				} else if err != nil {
					t.Fatalf("manual shortcut blocked an unrelated style save: %v\n%s", err, out)
				}
			}
			assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
			if name == "managed" {
				if err := os.Remove(manual); err != nil {
					t.Fatal(err)
				}
				if out, err := f.run("", "cantrip", "config", "set", "glow_style", "horizon"); err != nil {
					t.Fatalf("managed activation did not retry after conflict removal: %v\n%s", err, out)
				}
				if got, err := os.ReadFile(filepath.Join(f.home, "binding-loaded")); err != nil || strings.TrimSpace(string(got)) != "RETURN" {
					t.Fatalf("managed chord was not activated: %q, %v", got, err)
				}
			}
		})
	}
}

func TestInstalledLinuxDeclinedDofileRepairRetiresVerifiedActivation(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("yes\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(f.home, "cantrip.service.enabled")); err != nil {
		t.Fatal(err)
	}
	if out, err := f.run("units\nquit\n", "cantrip", "setup"); err != nil || !f.status(t).ActivationPending {
		t.Fatalf("could not stage unrelated activation: %v\n%s", err, out)
	}
	writeFile(t, f.hyprConfig(), "-- user config\n", 0o600)
	f.manualHyprReload(t)
	manual := filepath.Join(f.home, "manual-chord/.marker")
	writeFile(t, manual, "SPACE\n", 0o600)
	before := f.calls(t)
	if out, err := f.run("dofile\nno\nquit\n", "cantrip", "setup"); err != nil || !strings.Contains(out, "[dofile] — declined") {
		t.Fatalf("explicit opt-out was not recorded: %v\n%s", err, out)
	}
	if st := f.status(t); st.Outcomes["dofile"] != setup.Declined || !st.ActivationPending || st.ActivationLua {
		t.Fatalf("opt-out changed unrelated activation: %+v", st)
	}
	writeFile(t, manual, "RETURN\n", 0o600)
	for _, edit := range [][2]string{{"hotkey", "CTRL + RETURN"}, {"glow_style", "notch"}, {"glow_style", "orbit"}} {
		if out, err := f.run("", "cantrip", "config", "set", edit[0], edit[1]); err != nil {
			t.Fatalf("save %v after opt-out: %v\n%s", edit, err, out)
		}
	}
	if out, err := f.run("activation\n", "cantrip", "setup"); err != nil || f.status(t).ActivationPending {
		t.Fatalf("activate services with a manual chord: %v\n%s", err, out)
	}
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))

	if err := os.Remove(filepath.Join(f.home, "cantrip.service.enabled")); err != nil {
		t.Fatal(err)
	}
	if out, err := f.run("units\n", "cantrip", "setup"); err != nil || !f.status(t).ActivationPending {
		t.Fatalf("stage another service repair with a manual chord: %v\n%s", err, out)
	}
	before = f.calls(t)
	if out, err := f.run("", "cantrip"); err != nil || f.status(t).ActivationPending {
		t.Fatalf("resume service activation with a manual chord: %v\n%s", err, out)
	}
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	if got, err := os.ReadFile(manual); err != nil || string(got) != "RETURN\n" {
		t.Fatalf("service activation changed the manual chord: %q, %v", got, err)
	}
}

func TestInstalledLinuxDofileDeclineDoesNotClearPendingReload(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("yes\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	writeFile(t, filepath.Join(f.home, "fail-reload/.marker"), "", 0o600)
	if out, err := f.run("", "cantrip", "config", "set", "hotkey", "CTRL + RETURN"); err == nil || !strings.Contains(out, "reload not verified") {
		t.Fatalf("expected failed reload: %v\n%s", err, out)
	}
	writeFile(t, f.hyprConfig(), "-- user config\n", 0o600)
	before := f.calls(t)
	if out, err := f.run("dofile\nno\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "reload pending") || f.status(t).Outcomes["dofile"] != setup.Completed {
		t.Fatalf("decline consumed an outstanding reload: %v\n%s", err, out)
	}
	assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
}

func TestInstalledLinuxConfigReenablesShortcutThroughHomeInclude(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("no\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	writeFile(t, f.hyprConfig(), `dofile(os.getenv("HOME") .. "/.config/cantrip/hypr.lua")`+"\n", 0o600)
	f.manualHyprReload(t)
	for _, step := range []struct{ hotkey, loaded string }{{"none", ""}, {"CTRL + RETURN", "RETURN"}} {
		before := f.calls(t)
		if out, err := f.run("", "cantrip", "config", "set", "hotkey", step.hotkey); err != nil {
			t.Fatalf("save %s: %v\n%s", step.hotkey, err, out)
		}
		if got, err := os.ReadFile(filepath.Join(f.home, "binding-loaded")); err != nil || strings.TrimSpace(string(got)) != step.loaded {
			t.Fatalf("save %s left binding %q: %v", step.hotkey, got, err)
		}
		if !strings.Contains(strings.TrimPrefix(f.calls(t), before), "hyprctl reload") {
			t.Fatalf("did not reload after changing shortcut to %s", step.hotkey)
		}
	}
}

func TestInstalledLinuxDeclinedWidgetRepairRetiresOwnership(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "omarchy")
	if out, err := f.run("yes\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	widget := filepath.Join(f.home, "bar-widget")
	if err := os.Remove(widget); err != nil {
		t.Fatal(err)
	}
	if out, err := f.run("bar\nno\nquit\n", "cantrip", "setup"); err != nil || f.status(t).Outcomes["bar"] != setup.Declined {
		t.Fatalf("declined repair did not retire absent widget: %v\n%s", err, out)
	}
	writeFile(t, widget, "manual", 0o600)
	before := f.calls(t)
	if out, err := f.run("", "cantrip", "setup", "--remove"); err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	if body, err := os.ReadFile(widget); err != nil || string(body) != "manual" || strings.Contains(strings.TrimPrefix(f.calls(t), before), "omarchy plugin disable") {
		t.Fatalf("removal changed a later manually added widget: %v, %s", err, body)
	}
}

const remoteSetupConfig = `[asr]
mode = "remote"
remote_endpoint = "https://remote.invalid/v1/audio/transcriptions"
remote_model = "remote-model"
`

func TestInstalledLinuxSetupRejectsShellOnlyRoutingBeforeEffects(t *testing.T) {
	bin := buildTestBin(t)
	for _, firstRun := range []bool{true, false} {
		name := "repairs"
		if firstRun {
			name = "first run"
		}
		t.Run(name, func(t *testing.T) {
			f := installedLinuxSetup(t, bin, "desktop-bind")
			if !firstRun {
				if out, err := f.run("no\n", "cantrip"); err != nil {
					t.Fatalf("first run: %v\n%s", err, out)
				}
				if err := os.Remove(filepath.Join(f.home, "cantrip-asr.service.enabled")); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, f.configPath(), remoteSetupConfig, 0o600)
			writeFile(t, filepath.Join(f.home, "manager-unset"), "CANTRIP_ASR_MODE\n", 0o600)
			f.extraEnv = []string{"CANTRIP_ASR_MODE=local"}
			before := ""
			if firstRun {
				if out, err := f.run("", "cantrip"); err == nil || !strings.Contains(out, "settings differ from user systemd") || f.status(t).NextStep != "model" {
					t.Fatalf("manager mismatch did not stop setup at model: %v\n%s", err, out)
				}
			} else {
				before = f.calls(t)
				for _, row := range []string{"model", "units"} {
					if out, err := f.run(row+"\n", "cantrip", "setup"); err == nil || !strings.Contains(out, "settings differ from user systemd") {
						t.Fatalf("manager mismatch did not block %s repair: %v\n%s", row, err, out)
					}
				}
			}
			calls := strings.TrimPrefix(f.calls(t), before)
			assertNoSetupEffects(t, calls)
			if strings.Contains(calls, "curl ") || strings.Contains(calls, "systemctl --user link") {
				t.Fatalf("shell-only local override touched the recognizer:\n%s", calls)
			}
		})
	}
}

func TestInstalledLinuxChecklistRefreshesBeforeDispatch(t *testing.T) {
	bin := buildTestBin(t)
	t.Run("model route", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "bad-model")
		if out, err := f.run("", "cantrip"); err == nil || f.status(t).NextStep != "model" {
			t.Fatalf("first run did not stop at model: %v\n%s", err, out)
		}
		for _, name := range []string{"asr-running", "bad-model/.marker"} {
			if err := os.Remove(filepath.Join(f.home, name)); err != nil {
				t.Fatal(err)
			}
		}
		before := f.calls(t)
		out, err := f.runAfterMenu(t, "2\n", func() { writeFile(t, f.configPath(), remoteSetupConfig, 0o600) })
		if err != nil || !strings.Contains(out, "[model] — not applicable") || f.status(t).NextStep != "units" {
			t.Fatalf("model selection was lost or used an outdated route: %v\n%s", err, out)
		}
		assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
	})
	t.Run("hotkey conflict", func(t *testing.T) {
		f := installedLinuxSetup(t, bin, "")
		writeFile(t, f.configPath(), "hotkey = 'CTRL + RETURN'\n[asr]\nmode = 'local'\n", 0o600)
		if out, err := f.run("", "cantrip"); err == nil || f.status(t).NextStep != "dofile" {
			t.Fatalf("first run did not stop at dofile: %v\n%s", err, out)
		}
		body, err := os.ReadFile(f.luaPath())
		if err != nil {
			t.Fatal(err)
		}
		out, err := f.runAfterMenu(t, "hypr-lua\n", func() {
			writeFile(t, f.configPath(), "hotkey = 'CTRL + SPACE'\n[asr]\nmode = 'local'\n", 0o600)
			writeFile(t, filepath.Join(f.home, "conflict/.marker"), "", 0o600)
		})
		if err == nil || !strings.Contains(out, "hotkey conflict for CTRL + SPACE") {
			t.Fatalf("Lua selection checked the wrong chord: %v\n%s", err, out)
		}
		if current, err := os.ReadFile(f.luaPath()); err != nil || !bytes.Equal(body, current) || f.status(t).ActivationPending {
			t.Fatalf("a conflicting new chord was installed: %v\n%s", err, current)
		}
	})
}

func TestInstalledLinuxChecklistRepairsOnlySafeStableCLILinks(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("no\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	link := filepath.Join(f.home, "state/cantrip/cli")
	for _, state := range []string{"missing", "dangling", "another install", "regular file"} {
		t.Run(state, func(t *testing.T) {
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			switch state {
			case "dangling":
				if err := os.Symlink(filepath.Join(f.home, "absent"), link); err != nil {
					t.Fatal(err)
				}
			case "another install":
				other := filepath.Join(f.home, "old-cantrip")
				writeFile(t, other, "#!/bin/sh\n", 0o700)
				if err := os.Symlink(other, link); err != nil {
					t.Fatal(err)
				}
			case "regular file":
				writeFile(t, link, "personal", 0o600)
			}
			want := "[config] — pending"
			if state == "regular file" {
				want = "[config] — blocked"
			}
			before := f.calls(t)
			if out, err := f.run("", "cantrip", "setup"); err != nil || !strings.Contains(out, want) {
				t.Fatalf("checklist did not report the broken link: %v\n%s", err, out)
			}
			assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
			if state == "missing" {
				assertMissing(t, link)
			}
			out, err := f.run("config\n", "cantrip", "setup")
			if state == "regular file" {
				if err == nil || !strings.Contains(out, "stable CLI link") {
					t.Fatalf("repair did not refuse a regular file: %v\n%s", err, out)
				}
				if got, err := os.ReadFile(link); err != nil || string(got) != "personal" {
					t.Fatalf("repair changed a personal file: %v, %s", err, got)
				}
				return
			}
			if err != nil || !strings.Contains(out, "[config] — verified") {
				t.Fatalf("link repair: %v\n%s", err, out)
			}
			if target, err := os.Readlink(link); err != nil || target != filepath.Join(f.prefix, "bin/cantrip") {
				t.Fatalf("link was not restored: %q, %v", target, err)
			}
			assertNoSetupEffects(t, strings.TrimPrefix(f.calls(t), before))
		})
	}
}

func TestInstalledLinuxBindingCLIFallbackUsesSetupOwnership(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "desktop-bind")
	if out, err := f.run("no\n", "cantrip"); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	if err := os.Remove(filepath.Join(f.home, "state/cantrip/cli")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.home, "other.lua")
	f.extraEnv = []string{"CANTRIP_HYPR_LUA=" + other}
	if out, err := f.run("", "cantrip", "config", "set", "hotkey", "CTRL + RETURN"); err == nil || !strings.Contains(out, "CANTRIP_HYPR_LUA no longer points to") {
		t.Fatalf("fallback ignored the setup ownership receipt: %v\n%s", err, out)
	}
	assertMissing(t, other)
	f.extraEnv = nil
	if out, err := f.run("", "cantrip", "config", "set", "hotkey", "CTRL + RETURN"); err != nil {
		t.Fatalf("fallback could not update owned Lua: %v\n%s", err, out)
	}
	if body, err := os.ReadFile(f.luaPath()); err != nil || !strings.Contains(string(body), filepath.Join(f.prefix, "bin/cantrip")) {
		t.Fatalf("owned Lua did not use executable fallback: %v\n%s", err, body)
	}
}

func TestInstalledLinuxPipedBlankDeclinesOnlyTheFirstOffer(t *testing.T) {
	f := installedLinuxSetup(t, buildTestBin(t), "omarchy")
	writeFile(t, filepath.Join(f.home, "desktop-bind/.marker"), "", 0o600)
	if out, err := f.run("\nyes\n", "cantrip", "setup"); err != nil {
		t.Fatalf("piped legacy answers: %v\n%s", err, out)
	}
	if st := f.status(t); st.Outcomes["dofile"] != setup.Declined || st.Outcomes["bar"] != setup.Completed {
		t.Fatalf("piped answers changed positions: %+v", st)
	}
	if body, err := os.ReadFile(f.hyprConfig()); err != nil || string(body) != "-- user config\n" {
		t.Fatalf("blank answer edited Hyprland configuration: %v\n%s", err, body)
	}
}

func TestInstalledLinuxPipedMenuDoesNotAssumeConsent(t *testing.T) {
	bin := buildTestBin(t)
	for name, input := range map[string]string{"delayed quit": "quit\n", "partial EOF": "qu"} {
		t.Run(name, func(t *testing.T) {
			f := installedLinuxSetup(t, bin, "desktop-bind")
			if out, err := f.runAfterMenu(t, input, func() { time.Sleep(350 * time.Millisecond) }); err != nil {
				t.Fatalf("menu did not wait for a decision: %v\n%s", err, out)
			}
			assertMissing(t, f.configPath())
			assertNoSetupEffects(t, f.calls(t))
		})
	}
}

func assertNoSetupEffects(t *testing.T, calls string) {
	t.Helper()
	for _, effect := range []string{"systemctl --user enable", "systemctl --user restart", "systemctl --user disable", "hyprctl reload", "omarchy bar put", "omarchy plugin disable"} {
		if strings.Contains(calls, effect) {
			t.Errorf("unexpected setup effect %s:\n%s", effect, calls)
		}
	}
}

func TestInstalledLinuxSetupResumesEveryCheckpoint(t *testing.T) {
	bin := buildTestBin(t)
	for _, checkpoint := range []string{"model", "units", "hypr-lua", "dofile", "plugin", "bar", "activation"} {
		for _, launcher := range []string{"bare", "desktop"} {
			t.Run(checkpoint+"/"+launcher, func(t *testing.T) {
				f := installedLinuxSetup(t, bin, "omarchy")
				writeFile(t, filepath.Join(f.home, "desktop-bind/.marker"), "", 0o600)
				// Interrupt the setup shell after it reads the persisted next step
				// and before it starts that step. The tools in earlier steps ran normally.
				clock, err := os.ReadFile(filepath.Join(f.tools, "clock.bash"))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(f.tools, "clock.bash"), string(clock)+`
if [[ ${1:-} == session-setup ]]; then
  jq() {
    local next target
    if [[ $* == '-r .next_step' && -f $HOME/interrupt-before ]]; then
      next=$(command jq "$@")
      IFS= read -r target < "$HOME/interrupt-before"
      if [[ ${next:-activation} == "$target" ]]; then kill -TERM "$$"; fi
      printf '%s\n' "$next"
    else
      command jq "$@"
    fi
  }
fi
`, 0o644)
				interrupt := filepath.Join(f.home, "interrupt-before")
				writeFile(t, interrupt, checkpoint+"\n", 0o600)
				if out, err := f.run("no\nno\n", "cantrip"); err == nil {
					t.Fatalf("first run did not get interrupted:\n%s", out)
				}
				st := f.status(t)
				if checkpoint == "activation" {
					if !st.ActivationPending || !st.CanRun {
						t.Fatalf("activation should be pending after committing setup: %+v", st)
					}
				} else if st.NextStep != checkpoint || st.CanRun {
					t.Fatalf("wrong resume point: %+v", st)
				}
				if err := os.Remove(interrupt); err != nil {
					t.Fatal(err)
				}
				lostRecognizer := checkpoint == "units" || checkpoint == "activation"
				if lostRecognizer {
					// A reboot can lose the process while retaining the model checkpoint.
					if err := os.Remove(filepath.Join(f.home, "asr-running")); err != nil {
						t.Fatal(err)
					}
				}
				command := []string{"cantrip"}
				if launcher == "desktop" {
					command = f.desktopCommand(t)
				}
				before := f.calls(t)
				out, err := f.run("no\nno\n", command...)
				if err != nil {
					t.Fatalf("relaunch: %v\n%s", err, out)
				}
				if after := f.status(t); after.Kind != setup.Current || after.ActivationPending {
					t.Fatalf("relaunch did not finish setup: %+v", after)
				}
				retry := strings.TrimPrefix(f.calls(t), before)
				if lostRecognizer {
					start := strings.Index(retry, "systemctl --user restart cantrip-asr.service")
					health := strings.Index(retry, "http://127.0.0.1:8786/health")
					daemon := strings.Index(retry, "systemctl --user restart cantrip-overlay.service cantrip.service")
					if start < 0 || health <= start || daemon <= health {
						t.Fatalf("did not start and verify the recognizer before the daemon:\n%s", retry)
					}
				}
				if st.Outcomes["model"] == setup.Completed && !lostRecognizer && strings.Contains(retry, "/health") ||
					st.Outcomes["units"] == setup.Completed && strings.Contains(retry, "systemctl --user enable") ||
					st.Outcomes["dofile"] == setup.Declined && strings.Contains(out, "Add Cantrip's dofile") ||
					st.Outcomes["bar"] == setup.Declined && strings.Contains(out, "Omarchy bar?") {
					t.Fatalf("relaunch repeated a recorded step:\n%s\n%s", out, retry)
				}
			})
		}
	}
}

type installedLinuxFixture struct {
	linuxSetupFixture
	prefix   string
	extraEnv []string
}

func installedLinuxSetup(t *testing.T, bin, marker string) installedLinuxFixture {
	t.Helper()
	f := installedLinuxFixture{linuxSetupFixture: setupFixture(t, marker)}
	f.prefix = filepath.Join(filepath.Dir(f.home), "installed")
	body, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(f.work, "bin/cantrip"), string(body), 0o755)
	writeFile(t, filepath.Join(f.work, "bin/edge-glow.frag.qsb"), "shader", 0o644)
	writeFile(t, filepath.Join(f.work, "bin/cantrip-theme-render"), "prebuilt renderer", 0o755)
	if out, err := f.runMake("install", "PREFIX="+f.prefix, "UV_BIN="+filepath.Join(f.tools, "uv")); err != nil {
		t.Fatalf("stage package: %v\n%s", err, out)
	}
	if err := os.RemoveAll(f.work); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"git", "make", "go", "qsb", "g++", "pkg-config"} {
		if err := os.Remove(filepath.Join(f.tools, name)); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, f.hyprConfig(), "-- user config\n", 0o600)
	return f
}

func (f installedLinuxFixture) run(input string, command ...string) (string, error) {
	cmd := exec.Command(filepath.Join(f.prefix, "bin", command[0]), command[1:]...)
	cmd.Dir = f.home
	cmd.Env = append(f.env(), "PATH="+filepath.Join(f.prefix, "bin")+":"+f.tools)
	cmd.Env = append(cmd.Env, f.extraEnv...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f installedLinuxFixture) manualHyprReload(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(f.tools, "hyprctl"), "reload")
	cmd.Env = f.env()
	if got, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(got)) != "ok" {
		t.Fatalf("reload manually edited Hyprland configuration: %v\n%s", err, got)
	}
}

func (f installedLinuxFixture) runAfterMenu(t *testing.T, input string, beforeAnswer func()) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	cmd := exec.CommandContext(ctx, filepath.Join(f.prefix, "bin/cantrip"), "setup")
	cmd.Stdin, cmd.Dir, cmd.Env = reader, f.home, f.env()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = reader.Close() // Only the child may hold the read end, so a write after it exits fails.
	pipe := bufio.NewReader(stdout)
	var before strings.Builder
	for !strings.Contains(before.String(), "q to quit: ") {
		b, err := pipe.ReadByte()
		if err != nil {
			_ = cmd.Wait()
			t.Fatalf("setup did not show its menu: %v\n%s%s", err, before.String(), stderr.String())
		}
		before.WriteByte(b)
	}
	beforeAnswer()
	_, inputErr := io.WriteString(writer, input)
	_ = writer.Close()
	after, _ := io.ReadAll(pipe)
	err = cmd.Wait()
	if inputErr != nil {
		t.Fatalf("setup stopped reading before selection: %v\n%s%s%s", inputErr, before.String(), after, stderr.String())
	}
	return before.String() + string(after) + stderr.String(), err
}

func (f installedLinuxFixture) configPath() string {
	return filepath.Join(f.home, ".config/cantrip/config.toml")
}
func (f installedLinuxFixture) luaPath() string {
	return filepath.Join(f.home, ".config/cantrip/hypr.lua")
}
func (f installedLinuxFixture) hyprConfig() string {
	return filepath.Join(f.home, ".config/hypr/hyprland.lua")
}
func (f installedLinuxFixture) dofile() string { return `dofile("` + f.luaPath() + `")` }

func (f installedLinuxFixture) desktopCommand(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.prefix, "share/applications/cantrip.desktop"))
	if err != nil || !strings.Contains(string(data), "\nTerminal=true\n") {
		t.Fatalf("desktop entry must open a terminal: %v\n%s", err, data)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if args, ok := strings.CutPrefix(line, "Exec="); ok && args != "" {
			return strings.Fields(args)
		}
	}
	t.Fatal("desktop entry has no command")
	return nil
}

func (f installedLinuxFixture) status(t *testing.T) setup.Status {
	t.Helper()
	var st setup.Status
	out, err := f.run("", "cantrip", "setup", "--status", "--json")
	if err != nil || json.Unmarshal([]byte(out), &st) != nil {
		t.Fatalf("setup status: %v\n%s", err, out)
	}
	return st
}

func (f linuxSetupFixture) services(t *testing.T) {
	t.Helper()
	// The fake systemctl signals when the daemon would start. Supply actual
	// sockets so the installed CLI exercises its ordinary status path.
	done := make(chan struct{})
	finished := make(chan struct{})
	t.Cleanup(func() { close(done); <-finished })
	go func() {
		defer close(finished)
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if _, err := os.Stat(filepath.Join(f.home, "daemon-running")); err != nil {
					continue
				}
			}
			break
		}
		overlay, err := net.Listen("unix", filepath.Join(f.runtimeDir, "cantrip-overlay.sock"))
		if err != nil {
			t.Error(err)
			return
		}
		defer overlay.Close()
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(f.runtimeDir, "cantrip.sock"), Net: "unix"})
		if err != nil {
			t.Error(err)
			return
		}
		defer listener.Close()
		for {
			select {
			case <-done:
				return
			default:
			}
			_ = listener.SetDeadline(time.Now().Add(20 * time.Millisecond))
			conn, err := listener.AcceptUnix()
			if err != nil {
				continue
			}
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			_, _ = bufio.NewReader(conn).ReadString('\n')
			phase := "idle"
			if _, err := os.Stat(filepath.Join(f.home, "dictating/.marker")); err == nil {
				phase = "listening"
			}
			state := map[string]any{
				"pid": 10, "phase": phase, "hotkey": "CTRL + SPACE", "asr_mode": "local", "asr_prefer": "remote",
				"local_endpoint": "http://127.0.0.1:8786/v1/audio/transcriptions", "local_model": "istupakov/parakeet-tdt-0.6b-v3-onnx",
				"postprocess_enabled": false, "last_text": "PRIVATE-TRANSCRIPT",
			}
			for marker, change := range map[string]map[string]any{
				"configured":    {"asr_mode": "auto", "postprocess_enabled": true},
				"override-mode": {"asr_mode": "remote"}, "override-endpoint": {"local_endpoint": "https://private-endpoint.invalid"},
				"override-model": {"local_model": "private-model"}, "override-cleanup": {"postprocess_enabled": true},
			} {
				if _, err := os.Stat(filepath.Join(f.home, marker, ".marker")); err == nil {
					for key, value := range change {
						state[key] = value
					}
				}
			}
			_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "state": state})
			_ = conn.Close()
		}
	}()
}
