package main

import (
	"bufio"
	"encoding/json"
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
		if out, err := f.run("yes\n", "cantrip", "setup"); err != nil || !strings.Contains(out, "is loaded") {
			t.Fatalf("explicit setup should offer again: %v\n%s", err, out)
		}
		before = f.calls(t)
		if out, err := f.run("", "cantrip", "setup"); err != nil || f.calls(t) != before {
			t.Fatalf("completed setup should change nothing: %v\n%s", err, out)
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
		if st := f.status(t); st.Kind != setup.Current {
			t.Fatalf("version was not published before activation: %+v", st)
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
	if out, err := f.runMake("install", "PREFIX="+f.prefix, "UV_BIN="+filepath.Join(f.tools, "uv")); err != nil {
		t.Fatalf("stage package: %v\n%s", err, out)
	}
	if err := os.RemoveAll(f.work); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"git", "make", "go", "qsb"} {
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
