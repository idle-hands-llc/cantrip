package themes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func renderFixturePNG(t *testing.T, size image.Point) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rectangle{Max: size})
	img.SetNRGBA(size.X-1, size.Y-1, color.NRGBA{R: 160, G: 32, B: 16, A: 128})
	var data bytes.Buffer
	must(t, png.Encode(&data, img))
	return data.Bytes()
}

func TestRenderPNGWire(t *testing.T) {
	s := testStore(t)
	wire, err := os.ReadFile("testdata/render-v1.json")
	must(t, err)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	want := renderFixturePNG(t, image.Pt(1440, 270))
	must(t, os.WriteFile(filepath.Join(dir, "strip.png"), want, 0600))
	helper := testTool(t, `
[ "$#" = 1 ] && [ "$1" = --render-theme ] || exit 1
/bin/cat > "$FIXTURE/request"
/bin/cat "$FIXTURE/strip.png"`)
	got, err := s.RenderPNG(t.Context(), helper, "orbit")
	must(t, err)
	if !bytes.Equal(got, want) {
		t.Fatal("renderer output was altered")
	}
	actual, err := os.ReadFile(filepath.Join(dir, "request"))
	must(t, err)
	var gotRequest, wantRequest any
	must(t, json.Unmarshal(actual, &gotRequest))
	must(t, json.Unmarshal(wire, &wantRequest))
	if !reflect.DeepEqual(gotRequest, wantRequest) {
		t.Fatalf("wire request = %s; want %s", actual, wire)
	}
}

func TestRenderPNGFailures(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	valid := renderFixturePNG(t, image.Pt(1440, 270))
	for name, data := range map[string][]byte{
		"wrong-size": renderFixturePNG(t, image.Pt(480, 270)),
		"truncated":  valid[:len(valid)-1],
		"trailing":   append(bytes.Clone(valid), 1),
	} {
		must(t, os.WriteFile(filepath.Join(dir, name), data, 0600))
	}
	for _, tc := range []struct {
		name, script, want string
		cause              error
	}{
		{name: "missing", want: "renderer unavailable", cause: ErrRendererUnavailable},
		{name: "backend", script: "echo 'no GPU device' >&2; exit 2", want: "no GPU device", cause: ErrRendererUnavailable},
		{name: "rejected", script: "echo 'native pipeline rejected' >&2; exit 1", want: "native pipeline rejected"},
		{name: "timeout", script: `while :; do :; done`, want: "deadline exceeded", cause: context.DeadlineExceeded},
		{name: "wrong-size", script: `/bin/cat "$FIXTURE/wrong-size"`, want: "1440x270"},
		{name: "truncated", script: `/bin/cat "$FIXTURE/truncated"`, want: "PNG"},
		{name: "trailing", script: `/bin/cat "$FIXTURE/trailing"`, want: "PNG"},
		{name: "not-png", script: "echo invalid", want: "PNG"},
		{name: "too-large", script: `/bin/dd if=/dev/zero bs=1048576 count=3 2>/dev/null`, want: "exceeds"},
		{name: "noisy-error", script: `echo rejected >&2; /bin/dd if=/dev/zero bs=1048576 count=1 >&2 2>/dev/null; exit 1`, want: "diagnostics truncated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper := filepath.Join(dir, "absent")
			if tc.script != "" {
				helper = testTool(t, tc.script)
			}
			ctx := t.Context()
			if tc.name == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			data, err := s.RenderPNG(ctx, helper, "horizon")
			if data != nil || err == nil || !strings.Contains(err.Error(), tc.want) || (tc.cause != nil && !errors.Is(err, tc.cause)) {
				t.Fatalf("RenderPNG = %d bytes, %v; want %q", len(data), err, tc.want)
			}
			if len(err.Error()) > 9<<10 {
				t.Fatalf("diagnostic has %d bytes", len(err.Error()))
			}
		})
	}
}

func TestRenderPNGCustomWire(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the Go-only QSB fixture compiler; the bundled Metal proof covers MSL")
	}
	s := testStore(t)
	_, err := s.WriteSource("probe", []byte(sampleSource))
	must(t, err)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	must(t, os.WriteFile(filepath.Join(dir, "strip.png"), renderFixturePNG(t, image.Pt(1440, 270)), 0600))
	t.Setenv("CANTRIP_QSB", filepath.Join(dir, "missing-qsb"))
	helper := testTool(t, `
/bin/cat > "$FIXTURE/request"
: > "$FIXTURE/ready"
while [ ! -e "$FIXTURE/release" ]; do /bin/sleep 0.01; done
/bin/cat "$FIXTURE/strip.png"`)
	if _, err := s.RenderPNG(t.Context(), helper, "custom/probe"); err == nil || !strings.Contains(err.Error(), "qsb unavailable") {
		t.Fatalf("missing qsb: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "request")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("helper called without a prepared artifact: %v", err)
	}
	t.Setenv("CANTRIP_QSB", testTool(t, `printf fixture > "$8"`))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.RenderPNG(ctx, helper, "custom/probe")
		done <- err
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		select {
		case <-ticker.C:
		case err := <-done:
			t.Fatalf("renderer exited before readback: %v", err)
		case <-ctx.Done():
			t.Fatal("renderer did not reach readback")
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "request"))
	must(t, err)
	var got struct {
		Index  *int `json:"builtin_index"`
		Custom struct {
			Root string `json:"cache_root"`
			Leaf string `json:"leaf"`
		} `json:"custom"`
	}
	must(t, json.Unmarshal(data, &got))
	if got.Index != nil || got.Custom.Root != s.Cache || !ValidArtifactLeaf(QSB, got.Custom.Leaf) || !strings.HasPrefix(got.Custom.Leaf, "probe.") {
		t.Fatalf("custom wire request = %s", data)
	}
	path := filepath.Join(s.Cache, got.Custom.Leaf)
	assertContents(t, path, "fixture")
	file, err := os.Open(path)
	must(t, err)
	defer file.Close()
	tryEviction := func() error { return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
	if err := tryEviction(); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("artifact is not pinned during readback: %v", err)
	}
	must(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0600))
	must(t, <-done)
	must(t, tryEviction())
}
