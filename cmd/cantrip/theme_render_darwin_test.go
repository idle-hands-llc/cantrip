package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
)

// Run through macos/Tests/check-render.sh against a newly staged app.
func TestBundledThemeRender(t *testing.T) {
	bundle := os.Getenv("CANTRIP_RENDER_PROOF_APP")
	if bundle == "" {
		t.Skip("run macos/Tests/check-render.sh for the bundled Metal proof")
	}
	bin := filepath.Join(bundle, "Contents", "MacOS")
	cli, host := filepath.Join(bin, "cantrip"), filepath.Join(bin, "CantripApp")
	home := shortPrivateTempDir(t)
	sock, hostSock := filepath.Join(home, "d.sock"), filepath.Join(home, "h.sock")
	cfg, state := filepath.Join(home, "config.toml"), filepath.Join(home, "state")
	cache := filepath.Join(home, "cache", "cantrip", "themes")
	source := filepath.Join(home, "sources")
	env := []string{"HOME=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin",
		"CANTRIP_CONFIG=" + cfg, "XDG_STATE_HOME=" + state, "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"CANTRIP_SOCK=" + sock, "CANTRIP_HOST_SOCK=" + hostSock, "CANTRIP_THEMES_DIR=" + source}
	run := func(t *testing.T, input []byte, name string, args ...string) ([]byte, string, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 28*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir, cmd.Env, cmd.Stdin = home, env, bytes.NewReader(input)
		cmd.WaitDelay = 200 * time.Millisecond
		var diag bytes.Buffer
		cmd.Stderr = &diag
		out, err := cmd.Output()
		return out, diag.String(), err
	}
	// PATH alone is insufficient: custom compiler discovery checks standard brew paths.
	const profile = `(version 1) (allow default) (deny process-exec (regex #"/(glslangValidator|spirv-cross)$"))`
	draw := func(t *testing.T, id, output string, builtin bool) image.Image {
		t.Helper()
		args := []string{"theme", "render", id, "--out", output}
		var err error
		var stderr string
		if builtin {
			_, stderr, err = run(t, nil, "/usr/bin/sandbox-exec", append([]string{"-p", profile, cli}, args...)...)
		} else {
			_, stderr, err = run(t, nil, cli, args...)
		}
		if err != nil {
			t.Fatalf("render %s: %v: %s", id, err, stderr)
		}
		f, err := os.Open(filepath.Join(home, output))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		if size := img.Bounds().Size(); size != image.Pt(1440, 270) {
			t.Fatalf("rendered strip is %v, want 1440x270", size)
		}
		return img
	}

	// Representative middle-view samples ensure a wrong dispatch or a fallback
	// to Horizon is not accepted merely because it drew nonzero pixels.
	samples := map[string]struct {
		x, y int
		rgba [4]uint8
	}{
		"horizon":    {39, 130, [4]uint8{122, 180, 235, 255}},
		"orbit":      {175, 34, [4]uint8{205, 211, 250, 255}},
		"prism":      {49, 35, [4]uint8{108, 194, 174, 194}},
		"opal":       {49, 35, [4]uint8{200, 205, 89, 242}},
		"notch":      {257, 43, [4]uint8{30, 120, 77, 255}},
		"scope":      {293, 111, [4]uint8{61, 45, 17, 61}},
		"lissajous":  {343, 136, [4]uint8{94, 186, 142, 255}},
		"orb":        {399, 177, [4]uint8{160, 200, 247, 255}},
		"spectra":    {286, 218, [4]uint8{181, 213, 231, 231}},
		"sparks":     {414, 173, [4]uint8{255, 170, 32, 255}},
		"northern":   {365, 71, [4]uint8{183, 189, 124, 189}},
		"tide":       {258, 150, [4]uint8{197, 235, 235, 235}},
		"halftone":   {199, 38, [4]uint8{91, 75, 83, 131}},
		"tesla":      {58, 35, [4]uint8{136, 170, 255, 255}},
		"tally":      {238, 47, [4]uint8{255, 88, 76, 255}},
		"viewfinder": {33, 29, [4]uint8{244, 241, 234, 255}},
		"console":    {49, 153, [4]uint8{58, 209, 125, 242}},
	}
	for _, id := range config.GlowStyles {
		t.Run(id, func(t *testing.T) {
			img := draw(t, id, id+".png", true)
			for i := range 3 {
				if renderMaxAlpha(img, i) < 20 {
					t.Errorf("frame %d: no visible built-in pixels", i)
				}
			}
			p, ok := samples[id]
			if !ok {
				t.Fatalf("missing sample for %s", id)
			}
			compareRenderPixel(t, img.At(480+p.x, p.y), p.rgba, 12, 480+p.x, p.y)
		})
	}
	for _, path := range []string{cfg, state, sock, hostSock, source, filepath.Dir(filepath.Dir(cache))} {
		assertMissing(t, path)
	}
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	art, err := os.ReadFile("../../internal/themes/testdata/offscreen-levels.frag")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(source, "levels.frag"), string(art), 0600)
	writeFile(t, filepath.Join(source, "clear.frag"), "vec4 render(Shape s) { return vec4(0); }\n", 0600)
	writeFile(t, filepath.Join(source, "bad.frag"), "not valid GLSL;\n", 0600)
	img := draw(t, "custom/levels", "levels.png", false)
	for i, alpha := range []uint8{26, 128, 230} {
		for _, p := range []struct {
			x, y int
			want color.NRGBA
		}{
			{12, 8, color.NRGBA{R: 255, G: 64, A: alpha}},
			{96, 8, color.NRGBA{R: 26, G: 230, B: 102, A: alpha}},
			{12, 96, color.NRGBA{R: 64, G: 13, B: 204, A: alpha}},
			{96, 96, color.NRGBA{}},
		} {
			x := i*480 + p.x
			r, g, b, a := p.want.RGBA()
			compareRenderPixel(t, img.At(x, p.y), [4]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}, 3, x, p.y)
		}
	}
	t.Run("fragment-coordinates", func(t *testing.T) {
		writeFile(t, filepath.Join(source, "position.frag"), `
vec4 render(Shape s) {
    return gl_FragCoord.x < 20.0 && gl_FragCoord.y < 40.0 ? vec4(1.0) : vec4(0.0);
}
`, 0600)
		img := draw(t, "custom/position", "position.png", false)
		// The middle view is the thumbnail source; the same mark must restart in all three views.
		for i := range 3 {
			x := i * 480
			compareRenderPixel(t, img.At(x+12, 8), [4]uint8{255, 255, 255, 255}, 3, x+12, 8)
			compareRenderPixel(t, img.At(x+96, 8), [4]uint8{}, 3, x+96, 8)
			compareRenderPixel(t, img.At(x+12, 96), [4]uint8{}, 3, x+12, 96)
		}
	})
	clear := draw(t, "custom/clear", "clear.png", false)
	for i := range 3 {
		if renderMaxAlpha(clear, i) != 0 {
			t.Fatalf("transparent art returned visible pixels in frame %d", i)
		}
	}
	_, stderr, err := run(t, nil, cli, "theme", "render", "custom/bad", "--out", "bad.png")
	if err == nil || !strings.Contains(stderr, "bad.frag") {
		t.Fatalf("missing translation rejection: %v, %s", err, stderr)
	}
	assertMissing(t, filepath.Join(home, "bad.png"))
	for _, path := range []string{cfg, state, sock, hostSock, filepath.Join(source, "cantrip")} {
		assertMissing(t, path)
	}

	fixture, err := os.ReadFile("../../internal/themes/testdata/render-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var request map[string]any
	if err := json.Unmarshal(fixture, &request); err != nil {
		t.Fatal(err)
	}
	rejected := func(want string) {
		t.Helper()
		wire, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		out, stderr, err := run(t, wire, host, "--render-theme")
		if err == nil || len(out) != 0 || !strings.Contains(stderr, want) {
			t.Fatalf("expected %q and no PNG, got %v, stderr=%s, %d stdout bytes", want, err, stderr, len(out))
		}
	}
	request["schema"] = 2
	rejected("unsupported renderer schema")
	request["schema"] = 1
	delete(request, "builtin_index")
	leaf := "rejected." + strings.Repeat("f", 64) + ".msl"
	writeFile(t, filepath.Join(cache, leaf), `
#include <metal_stdlib>
using namespace metal;
struct In { float2 uv [[user(unproduced)]]; };
fragment float4 cantrip_fragment(In in [[stage_in]]) { return float4(in.uv, 0.0, 1.0); }
`, 0600)
	request["custom"] = map[string]string{"cache_root": cache, "leaf": leaf}
	rejected("Metal pipeline")
	request["custom"] = map[string]string{"cache_root": cache, "leaf": "../" + leaf}
	rejected("artifact filename")
}

func renderMaxAlpha(img image.Image, frame int) uint8 {
	var peak uint8
	for y := 0; y < 270; y++ {
		for x := frame * 480; x < (frame+1)*480; x++ {
			_, _, _, alpha := img.At(x, y).RGBA()
			peak = max(peak, uint8(alpha>>8))
		}
	}
	return peak
}

func compareRenderPixel(t *testing.T, pixel color.Color, want [4]uint8, tolerance, x, y int) {
	t.Helper()
	// Compare in premultiplied space so unpremultiplying an 8-bit low-alpha
	// readback does not amplify one channel's rounding error into a failure.
	r, g, b, a := pixel.RGBA()
	got := [4]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
	for i, value := range got {
		if delta := int(value) - int(want[i]); delta < -tolerance || delta > tolerance {
			t.Errorf("pixel (%d,%d) = %v, want %v (tolerance %d)", x, y, got, want, tolerance)
			return
		}
	}
}
