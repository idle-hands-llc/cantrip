//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

func TestThemeThumbnailCLI(t *testing.T) {
	dir := shortPrivateTempDir(t)
	prefix := filepath.Join(dir, "install")
	cli := filepath.Join(prefix, "bin", "cantrip")
	helper := filepath.Join(prefix, "lib", "cantrip", "cantrip-theme-render")
	if runtime.GOOS == "darwin" {
		cli = filepath.Join(prefix, "Cantrip.app", "Contents", "MacOS", "cantrip")
		helper = filepath.Join(filepath.Dir(cli), "CantripApp")
	}
	for _, path := range []string{filepath.Dir(cli), filepath.Dir(helper), filepath.Join(dir, "source")} {
		if err := os.MkdirAll(path, 0700); err != nil {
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
	var strip bytes.Buffer
	if err := png.Encode(&strip, image.NewNRGBA(image.Rect(0, 0, 1440, 270))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strip.png"), strip.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	writeFile(t, helper, `#!/bin/sh
/bin/cat >/dev/null
printf x >> "$HOME/calls"
while [ ! -e "$HOME/release" ]; do /bin/sleep 0.02; done
/bin/cat "$HOME/strip.png"
`, 0755)
	cfg := filepath.Join(dir, "config.toml")
	source := filepath.Join(dir, "source", "trace.frag")
	writeFile(t, source, "broken source", 0600)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, cli, args...)
		cmd.Env = []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir,
			"XDG_STATE_HOME=" + filepath.Join(dir, "state"), "CANTRIP_QSB=" + filepath.Join(dir, "qsb"),
			"CANTRIP_CONFIG=" + cfg, "CANTRIP_SOCK=" + filepath.Join(dir, "absent.sock"),
			"CANTRIP_HOST_SOCK=" + filepath.Join(dir, "host.sock"), "CANTRIP_THEMES_DIR=" + filepath.Dir(source)}
		cmd.WaitDelay = 100 * time.Millisecond
		return cmd
	}
	run := func(dst any, args ...string) {
		t.Helper()
		out, err := command(args...).Output()
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if err := json.Unmarshal(out, dst); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	var cat themeCatalog
	run(&cat, "theme", "list", "--json")
	if len(cat.CustomStyles) != 1 || cat.CustomStyles[0].Thumbnail.Status != "unchecked" || !slices.Equal(cat.ShortList, config.GlowStyles[:7]) {
		t.Fatalf("cold catalog: %+v", cat)
	}
	custom := cat.CustomStyles[0].Thumbnail
	builtin := cat.BuiltinStyles[0].Thumbnail
	var result themes.ThumbnailResult
	run(&result, "theme", "thumbnail", custom.ID, "--revision", custom.Revision)
	if result.Status != "unchecked" || result.Version != 1 {
		t.Fatalf("no custom consent: %+v", result)
	}
	assertMissing(t, filepath.Join(dir, "calls"))
	assertMissing(t, filepath.Join(dir, ".cache"))
	writeFile(t, source, "edited source", 0600)
	result = themes.ThumbnailResult{}
	run(&result, "theme", "thumbnail", custom.ID, "--revision", custom.Revision, "--allow-custom")
	if result.Status != "obsolete" || result.Revision != custom.Revision {
		t.Fatalf("stale approval: %+v", result)
	}
	assertMissing(t, filepath.Join(dir, "calls"))

	args := []string{"theme", "thumbnail", builtin.ID, "--revision", builtin.Revision}
	first, second := command(args...), command(args...)
	var a, b bytes.Buffer
	first.Stdout, second.Stdout = &a, &b
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Process.Kill(); _ = first.Wait() })
	for {
		cat = themeCatalog{}
		run(&cat, "theme", "list", "--json")
		if cat.BuiltinStyles[0].Thumbnail.Status == "pending" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("draw never became pending")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Process.Kill(); _ = second.Wait() })
	writeFile(t, filepath.Join(dir, "release"), "", 0600)
	for _, process := range []*exec.Cmd{first, second} {
		if err := process.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	for _, out := range []*bytes.Buffer{&a, &b} {
		result = themes.ThumbnailResult{} // Do not let the first reply fill gaps in the second.
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Status != "ready" || result.Path == "" || result.Revision != builtin.Revision {
			t.Fatalf("thumbnail result: %v: %s", err, out)
		}
	}
	if calls, err := os.ReadFile(filepath.Join(dir, "calls")); err != nil || string(calls) != "x" {
		t.Fatalf("duplicate helper work: %q, %v", calls, err)
	}
	cat = themeCatalog{}
	run(&cat, "theme", "list", "--json")
	if got := cat.BuiltinStyles[0].Thumbnail; got.Status != "ready" || got.Path != result.Path {
		t.Fatalf("warm catalog: %+v", got)
	}
	var selection themeSelectionResult
	run(&selection, "config", "set", "glow_style", "orbit", "--json")
	if !selection.Saved || selection.Reloaded || selection.ThumbnailRequest != nil {
		t.Fatalf("offline save: %+v", selection)
	}
	writeFile(t, cfg, `glow_style = "custom/trace"`, 0600)
	cat = themeCatalog{}
	run(&cat, "theme", "list", "--json")
	if !slices.Equal(cat.ShortList[:2], []string{"custom/trace", "orbit"}) || cat.ConfiguredStyle != "custom/trace" {
		t.Fatalf("manual config choice plus MRU: %+v", cat)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	cat = themeCatalog{}
	run(&cat, "theme", "list", "--json")
	if cat.MissingConfiguredStyle != "custom/trace" || cat.ShortList[0] != "orbit" || slices.Contains(cat.ShortList, "custom/trace") {
		t.Fatalf("deleted configured source: %+v", cat)
	}

	// Use the same installed CLI and renderer fixture for a custom draw that
	// must finish successfully while a separate CLI compiles and prunes.
	if runtime.GOOS != "linux" {
		return // The QSB compiler is overridable without host shader tools.
	}
	writeFile(t, filepath.Join(dir, "qsb"), `#!/bin/sh
if /bin/grep -q 'concurrent publication' "$9"; then
    : > "$HOME/compiling"
    while [ ! -e "$HOME/release" ]; do /bin/sleep 0.02; done
fi
printf compiled > "$8"
`, 0755)
	editable := string(themes.StarterSource())
	writeFile(t, source, editable, 0600)
	writeFile(t, filepath.Join(dir, "source", "other.frag"), editable, 0600)
	writeFile(t, filepath.Join(dir, "source", "concurrent.frag"), editable+"\n// concurrent publication", 0600)
	var prepared themeSelectionResult
	run(&prepared, "config", "set", "glow_style", "custom/trace", "--json")
	ref := prepared.ThumbnailRequest
	if ref == nil || ref.ID != "custom/trace" {
		t.Fatalf("custom selection: %+v", prepared)
	}
	artifactDir := filepath.Join(dir, ".cache", "cantrip", "themes")
	artifacts, err := filepath.Glob(filepath.Join(artifactDir, "trace.*.qsb"))
	if err != nil || len(artifacts) != 1 {
		t.Fatalf("compiled trace artifact: %v, %v", artifacts, err)
	}
	artifact := artifacts[0]
	if err := os.Chtimes(artifact, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 64; i++ { // Fill the compiler cache to force eviction.
		writeFile(t, filepath.Join(artifactDir, fmt.Sprintf("fill.%064x.qsb", i)), "compiled", 0600)
	}
	oldestUnpinned := filepath.Join(artifactDir, fmt.Sprintf("fill.%064x.qsb", 1))
	if err := os.Chtimes(oldestUnpinned, time.Unix(2, 0), time.Unix(2, 0)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"release", "calls"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(marker string) {
		t.Helper()
		for {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s", marker)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	draw := command("theme", "thumbnail", ref.ID, "--revision", ref.Revision, "--allow-custom")
	var output bytes.Buffer
	draw.Stdout = &output
	if err := draw.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = draw.Process.Kill(); _ = draw.Wait() })
	waitFor("calls")
	run(&selection, "config", "set", "glow_style", "custom/other", "--json")
	if data, err := os.ReadFile(artifact); err != nil || string(data) != "compiled" {
		t.Fatalf("compiler prune lost the renderer's pinned artifact: %q, %v", data, err)
	}
	assertMissing(t, oldestUnpinned)

	// Now release a second compile and the draw together so their publishers
	// and pruners contend in the same cache tree across processes.
	compile := command("config", "set", "glow_style", "custom/concurrent", "--json")
	var compilerOutput bytes.Buffer
	compile.Stdout, compile.Stderr = &compilerOutput, &compilerOutput
	if err := compile.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = compile.Process.Kill(); _ = compile.Wait() })
	waitFor("compiling")
	writeFile(t, filepath.Join(dir, "release"), "", 0600)
	if err := compile.Wait(); err != nil {
		t.Fatalf("compiler: %v, %s", err, &compilerOutput)
	}
	if err := draw.Wait(); err != nil {
		t.Fatalf("custom draw: %v", err)
	}
	result = themes.ThumbnailResult{}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.Status != "ready" || result.ThumbnailRef != *ref {
		t.Fatalf("custom publication: %v, %s", err, &output)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatal(err)
	}
	if still, err := png.Decode(bytes.NewReader(data)); err != nil || still.Bounds() != image.Rect(0, 0, 480, 270) {
		t.Fatalf("invalid published thumbnail: %v", err)
	}
	if data, err := os.ReadFile(source); err != nil || string(data) != editable {
		t.Fatalf("compiler prune changed editable source: %v", err)
	}
}

func TestShortThemeListDeduplicatesAndAllowsFewerThanSeven(t *testing.T) {
	available := map[string]bool{"orbit": true, "opal": true, "horizon": true}
	got := shortThemeList("orbit", []string{"orbit", "custom/deleted", "opal", "opal"}, []string{"horizon", "orbit", "opal"}, available)
	if !slices.Equal(got, []string{"orbit", "opal", "horizon"}) {
		t.Fatalf("short list: %v", got)
	}
}
