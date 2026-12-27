package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// An icns file stores its larger sizes as whole PNG files.
func TestLinuxIconMatchesMacAppIcon(t *testing.T) {
	icon, err := os.ReadFile("../../packaging/linux/cantrip.png")
	if err != nil {
		t.Fatal(err)
	}
	icns, err := os.ReadFile("../../macos/Resources/Cantrip.icns")
	if err != nil {
		t.Fatal(err)
	}
	if len(icon) == 0 || !bytes.Contains(icns, icon) {
		t.Fatal("packaging/linux/cantrip.png differs from the Mac app icon; copy the 256-pixel PNG out of macos/Resources/Cantrip.icns")
	}
}

func TestMakeInstallStagesWithoutSessionOrCheckout(t *testing.T) {
	f := setupFixture(t, "no-session")
	home := t.TempDir()
	stage := filepath.Join(t.TempDir(), "stage")
	bin := buildTestBin(t)
	binary, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(binary, []byte(checkout)) {
		t.Fatal("packaged binary embeds the checkout path")
	}
	writeFile(t, filepath.Join(f.work, "bin/cantrip"), string(binary), 0o755)
	writeFile(t, filepath.Join(f.work, "bin/edge-glow.frag.qsb"), "packaged shader", 0o644)
	writeFile(t, filepath.Join(f.work, "bin/cantrip-theme-render"), "prebuilt renderer", 0o755)
	for _, name := range []string{"ThemeGallery.qml", "ThemeChoice.qml"} {
		path := filepath.Join("omarchy-plugin", name)
		data, err := os.ReadFile(filepath.Join(checkout, path))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.work, path), string(data), 0o644)
	}
	// No user manager or build tools. HOME and the checkout are deliberately outside DESTDIR.
	localBin := filepath.Join(home, ".local", "bin")
	writeFile(t, filepath.Join(localBin, "uv"), "#!/bin/sh\nexit 1\n", 0o755)
	for _, name := range []string{"systemctl", "systemd-run", "go", "qsb", "g++", "pkg-config", "uv"} {
		if err := os.Remove(filepath.Join(f.tools, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, uvPath := range []string{"/opt/uv/bin/uv", "/usr/bin/uv"} {
		args := []string{"install", "PREFIX=/usr", "DESTDIR=" + stage}
		if uvPath != "/usr/bin/uv" {
			args = append(args, "UV_BIN="+uvPath)
		}
		cmd := exec.Command("make", args...)
		cmd.Dir = f.work
		cmd.Env = []string{"HOME=" + home, "PATH=" + localBin + ":" + f.tools, "XDG_STATE_HOME=" + filepath.Join(home, "state")}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("make install: %v\n%s", err, out)
		}
		unit, err := os.ReadFile(filepath.Join(stage, "usr/lib/systemd/user/cantrip-asr.service"))
		if err != nil || !bytes.Contains(unit, []byte(`ExecStart="`+uvPath+`" run --locked`)) ||
			!bytes.Contains(unit, []byte(`/usr/lib/cantrip/local-asr`)) || bytes.Contains(unit, []byte(home)) {
			t.Fatalf("ASR unit did not render final-system paths: %v\n%s", err, unit)
		}
	}
	for dir, want := range map[string]string{home: ".local", filepath.Dir(localBin): "bin", localBin: "uv"} {
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != want {
			t.Fatalf("install wrote outside DESTDIR at %s: %v, %v", dir, entries, err)
		}
	}
	prefix := filepath.Join(stage, "usr")
	for _, path := range []string{
		"bin/cantrip", "lib/cantrip/cantrip-theme-render", "lib/cantrip/linux.sh", "lib/cantrip/local-asr/server.py", "lib/cantrip/local-asr/pyproject.toml", "lib/cantrip/local-asr/uv.lock",
		"share/cantrip/overlay/shell.qml", "share/cantrip/overlay/GlowEffect.qml", "share/cantrip/overlay/edge-glow.frag.qsb", "share/cantrip/omarchy-plugin/Panel.qml",
		"share/cantrip/omarchy-plugin/ThemeGallery.qml", "share/cantrip/omarchy-plugin/ThemeChoice.qml",
		"lib/systemd/user/cantrip.service", "lib/systemd/user/cantrip-overlay.service", "lib/systemd/user/cantrip-asr.service",
		"share/applications/cantrip.desktop", "share/icons/hicolor/256x256/apps/cantrip.png", "share/licenses/cantrip/LICENSE", "share/licenses/cantrip/THIRD_PARTY_NOTICES.md",
	} {
		data, err := os.ReadFile(filepath.Join(prefix, path))
		if err != nil || len(data) == 0 {
			t.Fatalf("staged %s: %v", path, err)
		}
		if bytes.Contains(data, []byte(f.work)) || bytes.Contains(data, []byte(stage)) {
			t.Errorf("staged file %s contains the build/staging directory", path)
		}
	}
	// Launchers find the icon by the name in the desktop entry.
	if entry, err := os.ReadFile(filepath.Join(prefix, "share/applications/cantrip.desktop")); err != nil || !bytes.Contains(entry, []byte("\nIcon=cantrip\n")) {
		t.Errorf("desktop entry does not name the installed icon: %v\n%s", err, entry)
	}
	if info, err := os.Stat(filepath.Join(prefix, "lib/cantrip/cantrip-theme-render")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("renderer is not staged as an executable: %v, %v", info, err)
	}
	if err := os.Rename(f.work, f.work+"-moved"); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(prefix, "bin/cantrip")
	cmd := exec.Command(cli, "paths", "--json")
	cmd.Env = []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + f.runtimeDir}
	out, err := cmd.CombinedOutput()
	var paths map[string]string
	if err != nil || json.Unmarshal(out, &paths) != nil {
		t.Fatalf("staged paths: %v\n%s", err, out)
	}
	for _, key := range []string{"cli_path", "lib_dir", "share_dir", "setup_script", "asr_project_dir", "overlay_dir", "omarchy_plugin_dir", "user_unit_dir", "license_dir"} {
		path := paths[key]
		if !strings.HasPrefix(path, prefix+"/") {
			t.Errorf("%s = %q is outside the staged prefix", key, path)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("staged %s: %v", key, err)
		}
	}
	env := cmd.Env
	prepareTestSetup(t, cli, env)
	recorded := filepath.Join(home, ".local/state/cantrip/cli")
	if resolved, err := os.Readlink(recorded); err != nil || resolved != cli {
		t.Fatalf("setup did not record the staged CLI: %q, %v", resolved, err)
	}
	cmd = exec.Command(recorded, "config", "set", "hotkey", "CTRL+SPACE")
	cmd.Env = append(env, "PATH="+f.tools)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("config through recorded CLI: %v\n%s", err, out)
	}
	binding, err := os.ReadFile(filepath.Join(home, ".config/cantrip/hypr.lua"))
	if err != nil || !bytes.Contains(binding, []byte(recorded+"' toggle")) {
		t.Fatalf("Hyprland bind did not use the recorded CLI: %v\n%s", err, binding)
	}
}
