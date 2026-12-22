//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestThemeRenderInstalledFixture(t *testing.T) {
	home := shortPrivateTempDir(t)
	prefix := filepath.Join(home, "fixture install")
	cli := filepath.Join(prefix, "bin", "cantrip")
	helper := filepath.Join(prefix, "lib", "cantrip", "cantrip-theme-render")
	if runtime.GOOS == "darwin" {
		cli = filepath.Join(prefix, "Cantrip.app", "Contents", "MacOS", "cantrip")
		helper = filepath.Join(filepath.Dir(cli), "CantripApp")
	}
	for _, dir := range []string{filepath.Dir(cli), filepath.Dir(helper)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := os.ReadFile(buildTestBin(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, bin, 0755); err != nil {
		t.Fatal(err)
	}
	sources := filepath.Join(home, "source")
	cfg, state, sock := filepath.Join(home, "config.toml"), filepath.Join(home, "state"), filepath.Join(home, "absent.sock")
	env := []string{"HOME=" + home, "PATH=" + home, "XDG_RUNTIME_DIR=" + home, "XDG_STATE_HOME=" + state,
		"CANTRIP_THEMES_DIR=" + sources, "CANTRIP_CONFIG=" + cfg, "CANTRIP_SOCK=" + sock}
	run := func(want string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, cli, append([]string{"theme"}, args...)...)
		cmd.Dir, cmd.Env = home, env
		out, err := cmd.CombinedOutput()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(string(out), want)) {
			t.Fatalf("%v: got %q, %v; want %q", args, out, err, want)
		}
	}
	run("", "path")
	kit := filepath.Join(sources, "cantrip", "spec.md")
	if err := os.Remove(kit); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(home, "one strip.png")
	run("renderer unavailable", "render", "horizon", "--out", out)
	assertMissing(t, out)

	fixture := filepath.Join(home, "fixture.png")
	pixels := image.NewNRGBA(image.Rect(0, 0, 1440, 270))
	pixel := color.NRGBA{R: 168, G: 57, B: 24, A: 128}
	pixels.SetNRGBA(750, 25, pixel)
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, pixels); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture, pngBytes.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	writeFile(t, helper, `#!/bin/sh
[ "$#" = 1 ] && [ "$1" = --render-theme ] || exit 1
/bin/cat >/dev/null
/bin/cat "$HOME/fixture.png"
`, 0755)
	for _, id := range []string{"Horizon", "unknown", "./fixture.frag", "custom/../fixture", "custom/Upper", "-h"} {
		run("theme ID", "render", id, "--out", out)
		assertMissing(t, out)
	}
	run("theme render", "render", "horizon")
	run("", "render", "horizon", "--out", filepath.Base(out))
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds() != pixels.Bounds() || color.NRGBAModel.Convert(img.At(750, 25)) != pixel {
		t.Fatalf("bad decoded strip: %v", err)
	}
	for _, path := range []string{kit, cfg, state, sock, filepath.Join(home, ".cache")} {
		assertMissing(t, path)
	}

	link := filepath.Join(home, "link.png")
	missing := filepath.Join(home, "no-target.png")
	if err := os.Symlink(missing, link); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{out, link, filepath.Join(home, "absent-dir", "strip.png"), out + "/"} {
		run("--out", "render", "horizon", "--out", dest)
	}
	if current, err := os.ReadFile(out); err != nil || !bytes.Equal(current, data) {
		t.Fatalf("existing PNG was changed: %v", err)
	}
	if target, err := os.Readlink(link); err != nil || target != missing {
		t.Fatalf("existing symlink was changed: %q, %v", target, err)
	}
	assertMissing(t, missing)
	assertMissing(t, filepath.Join(home, "absent-dir"))

	// Even with an address accepting connections, render must leave it alone.
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	writeFile(t, cfg, "preserve saved configuration", 0600)
	receipt := filepath.Join(state, "cantrip", "setup.json")
	if err := os.MkdirAll(filepath.Dir(receipt), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, receipt, "preserve saved setup", 0600)
	// A destination created after preflight must survive the final publication too.
	writeFile(t, helper, `#!/bin/sh
set -eu
/bin/cat >/dev/null
/bin/ln -s no-target.png "$HOME/raced.png"
/bin/cat "$HOME/fixture.png"
`, 0755)
	run("--out", "render", "horizon", "--out", "raced.png")
	if dst, err := os.Readlink(filepath.Join(home, "raced.png")); err != nil || dst != "no-target.png" {
		t.Fatalf("racing output was changed: %q, %v", dst, err)
	}
	if staged, err := filepath.Glob(filepath.Join(home, ".cantrip-render-*")); err != nil || len(staged) != 0 {
		t.Fatalf("staging files left behind: %v, %v", staged, err)
	}
	for path, want := range map[string]string{cfg: "preserve saved configuration", receipt: "preserve saved setup"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("saved state changed: %s: %q, %v", path, got, err)
		}
	}
	if err := listener.SetDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.AcceptUnix()
	if conn != nil {
		conn.Close()
		t.Fatal("render contacted the daemon socket")
	}
	if e, ok := err.(net.Error); !ok || !e.Timeout() {
		t.Fatalf("checking the daemon socket: %v", err)
	}
}
