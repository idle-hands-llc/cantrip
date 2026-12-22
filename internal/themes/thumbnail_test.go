package themes

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestThumbnailCacheConcurrentColdWarmAndCorrupt(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	strip := image.NewNRGBA(image.Rect(0, 0, 1440, 270))
	want := color.NRGBA{R: 180, G: 43, B: 16, A: 120}
	strip.SetNRGBA(485, 3, want)
	var data bytes.Buffer
	must(t, png.Encode(&data, strip))
	must(t, os.WriteFile(filepath.Join(dir, "strip"), data.Bytes(), 0600))
	helper := testTool(t, `printf x >> "$FIXTURE/calls"; /bin/cat "$FIXTURE/strip"`)
	cache := s.Thumbnails(helper, "")
	ref := cache.BuiltinThumbnail("orbit")
	if got := cache.Status(ref); got.Status != "unchecked" || got.Path != "" {
		t.Fatalf("cold: %+v", got)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if got := cache.Render(t.Context(), ref, false, false); got.Status != "ready" {
				t.Errorf("render: %+v", got)
			}
		})
	}
	wg.Wait()
	assertContents(t, filepath.Join(dir, "calls"), "x")
	got := cache.Status(ref)
	if got.Status != "ready" || got.Revision != ref.Revision {
		t.Fatalf("warm: %+v", got)
	}
	file, err := os.Open(got.Path)
	must(t, err)
	still, err := png.Decode(file)
	file.Close()
	must(t, err)
	if still.Bounds() != image.Rect(0, 0, 480, 270) || color.NRGBAModel.Convert(still.At(5, 3)) != want {
		t.Fatalf("wrong conversational still: %v, %v", still.Bounds(), still.At(5, 3))
	}
	must(t, os.WriteFile(got.Path, []byte("invalid"), 0600))
	if got := cache.Status(ref); got.Status != "unchecked" {
		t.Fatalf("corrupt: %+v", got)
	}
	if got := cache.Render(t.Context(), ref, false, false); got.Status != "ready" {
		t.Fatalf("repair: %+v", got)
	}
	assertContents(t, filepath.Join(dir, "calls"), "xx")
}

func TestThumbnailCacheEvictionDoesNotTouchSources(t *testing.T) {
	s := testStore(t)
	path, err := s.WriteSource("keep", []byte(sampleSource))
	must(t, err)
	asset := filepath.Join(t.TempDir(), "packaged")
	var first ThumbnailRef
	for i := range maxCachedThumbnails + 1 {
		must(t, os.WriteFile(asset, bytes.Repeat([]byte{'x'}, i+1), 0600))
		cache := s.Thumbnails(filepath.Join(s.Cache, "absent-renderer"), asset)
		ref := cache.BuiltinThumbnail("orbit")
		if i == 0 {
			first = ref
		}
		if got := cache.Render(t.Context(), ref, false, false); got.Status != "unavailable_renderer" {
			t.Fatalf("attempt %d: %+v", i, got)
		}
		// Coarse file timestamps must not decide which record is oldest.
		written := time.Now().Add(time.Duration(i-maxCachedThumbnails-1) * time.Second)
		must(t, os.Chtimes(filepath.Join(s.Cache, thumbnailDirectory, cache.key(ref)+".json"), written, written))
	}
	must(t, os.WriteFile(asset, []byte("x"), 0600))
	cache := s.Thumbnails("", asset)
	if ref := cache.BuiltinThumbnail("orbit"); ref != first || cache.Status(ref).Status != "unchecked" {
		t.Fatalf("old entry survived pruning: %+v", cache.Status(ref))
	}
	entries, err := os.ReadDir(filepath.Join(s.Cache, thumbnailDirectory))
	must(t, err)
	if len(entries) != maxCachedThumbnails {
		t.Fatalf("cache has %d records", len(entries))
	}
	assertContents(t, path, sampleSource)
}

func TestThumbnailCustomConsentAndStaleRevision(t *testing.T) {
	s := testStore(t)
	path, err := s.WriteSource("probe", []byte(sampleSource))
	must(t, err)
	rev, err := s.SourceRevision("probe")
	must(t, err)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	helper := testTool(t, `: > "$FIXTURE/called"; exit 1`)
	cache := s.Thumbnails(helper, "")
	ref := CustomThumbnail("custom/probe", rev)
	if got := cache.Render(t.Context(), ref, false, false); got.Status != "unchecked" {
		t.Fatalf("no consent: %+v", got)
	}
	must(t, os.WriteFile(path, []byte(sampleSource+"\n// edited"), 0600))
	if got := cache.Render(t.Context(), ref, true, false); got.Status != "obsolete" {
		t.Fatalf("stale consent: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "called")); !os.IsNotExist(err) {
		t.Fatalf("renderer ran without current consent: %v", err)
	}
}

func TestThumbnailCustomChecksAndDropsChangedDraw(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the deterministic QSB override")
	}
	s := testStore(t)
	path, err := s.WriteSource("probe", []byte("broken source"))
	must(t, err)
	_, err = s.WriteSource("other", []byte(sampleSource))
	must(t, err)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	strip := renderFixturePNG(t, image.Pt(1440, 270))
	must(t, os.WriteFile(filepath.Join(dir, "strip"), strip, 0600))
	helper := testTool(t, `
/bin/cat >/dev/null
printf x >> "$FIXTURE/calls"
while [ ! -e "$FIXTURE/release" ]; do /bin/sleep 0.02; done
/bin/cat "$FIXTURE/strip"`)
	cache := s.Thumbnails(helper, "")
	refFor := func() ThumbnailRef {
		t.Helper()
		rev, err := s.SourceRevision("probe")
		must(t, err)
		return CustomThumbnail("custom/probe", rev)
	}
	broken := refFor()
	t.Setenv("CANTRIP_QSB", filepath.Join(dir, "missing-qsb"))
	if got := cache.Render(t.Context(), broken, true, false); got.Status != "unavailable_renderer" || !strings.Contains(got.Diagnostic, "qsb unavailable") {
		t.Fatalf("missing compiler: %+v", got)
	}
	t.Setenv("CANTRIP_QSB", testTool(t, `
if /bin/grep -q 'broken source' "$9"; then
    printf x >> "$FIXTURE/rejections"
    printf 'ERROR: 1:1: bad fragment\n' >&2
    exit 1
fi
printf compiled > "$8"`))
	if got := cache.Render(t.Context(), broken, true, true); got.Status != "failed_check" || !strings.Contains(got.Diagnostic, "probe.frag:1:") {
		t.Fatalf("broken custom shader: %+v", got)
	}
	past := time.Now().Add(-2 * thumbnailRetryDelay)
	must(t, os.Chtimes(filepath.Join(s.Cache, thumbnailDirectory, cache.key(broken)+".json"), past, past))
	if got := cache.Render(t.Context(), broken, true, false); got.Status != "failed_check" {
		t.Fatalf("previous rejection after cooldown: %+v", got)
	}
	assertContents(t, filepath.Join(dir, "rejections"), "x")
	if _, err := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(err) {
		t.Fatal("failed check reached the renderer")
	}
	must(t, os.WriteFile(path, []byte(sampleSource), 0600))
	fixed := refFor()
	if got := cache.Status(fixed); got.Status != "unchecked" || got.Diagnostic != "" || got.Revision == broken.Revision {
		t.Fatalf("stale verdict after edit: %+v", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	done := make(chan ThumbnailResult, 1)
	go func() { done <- cache.Render(ctx, fixed, true, false) }()
	for {
		if _, err := os.Stat(filepath.Join(dir, "calls")); err == nil {
			break
		}
		select {
		case got := <-done:
			t.Fatalf("draw ended before fixture was reached: %+v", got)
		case <-ctx.Done():
			t.Fatal("draw never reached renderer")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// Another compilation must complete while the renderer still holds its pin.
	a, err := s.Prepare(ctx, QSB, "other")
	must(t, err)
	must(t, a.Close())
	must(t, os.WriteFile(path, []byte(sampleSource+"\n// replaced during draw"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0600))
	if got := <-done; got.Status != "obsolete" || got.Path != "" {
		t.Fatalf("changed draw returned pixels: %+v", got)
	}
	if got := cache.Status(refFor()); got.Status != "unchecked" || got.Path != "" {
		t.Fatalf("replacement used pixels from the stale draw: %+v", got)
	}
	assertContents(t, filepath.Join(dir, "calls"), "x")
}

func TestThumbnailCompilerOutputFailureRetriesWithoutSourceChange(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the deterministic QSB override")
	}
	s := testStore(t)
	_, err := s.WriteSource("probe", []byte(sampleSource))
	must(t, err)
	rev, err := s.SourceRevision("probe")
	must(t, err)
	ref := CustomThumbnail("custom/probe", rev)
	strip := filepath.Join(t.TempDir(), "strip")
	must(t, os.WriteFile(strip, renderFixturePNG(t, image.Pt(1440, 270)), 0600))
	t.Setenv("FIXTURE_STRIP", strip)
	cache := s.Thumbnails(testTool(t, `/bin/cat "$FIXTURE_STRIP"`), "")
	t.Setenv("CANTRIP_QSB", testTool(t, `printf 'WARNING: 1:1: unused variable\nCould not write theme.qsb\n' >&2; exit 1`))
	failed := cache.Render(t.Context(), ref, true, false)
	if failed.Status != "unavailable_renderer" || !strings.Contains(failed.Diagnostic, "Could not write theme.qsb") {
		t.Fatalf("compiler output failure: %+v", failed)
	}
	t.Setenv("CANTRIP_QSB", testTool(t, `printf compiled > "$8"`))
	if got := cache.Render(t.Context(), ref, true, false); got != failed {
		t.Fatalf("compiler must cool down before retry: %+v", got)
	}
	past := time.Now().Add(-2 * thumbnailRetryDelay)
	must(t, os.Chtimes(filepath.Join(s.Cache, thumbnailDirectory, cache.key(ref)+".json"), past, past))
	if got := cache.Render(t.Context(), ref, true, false); got.Status != "ready" || got.ThumbnailRef != ref || got.Path == "" {
		t.Fatalf("draw after compiler recovery: %+v", got)
	}
}

func TestThumbnailCustomInfrastructureFailuresAreRetryable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the deterministic QSB override")
	}
	s := testStore(t)
	_, err := s.WriteSource("probe", []byte(sampleSource))
	must(t, err)
	rev, err := s.SourceRevision("probe")
	must(t, err)
	ref := CustomThumbnail("custom/probe", rev)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	t.Setenv("CANTRIP_QSB", testTool(t, `printf compiled > "$8"`))
	helper := testTool(t, `
if [ "$RENDER_EXIT" -ne 0 ]; then
    printf 'fixture renderer failure\n' >&2
    exit "$RENDER_EXIT"
fi
/bin/cat "$FIXTURE/strip"`)
	must(t, os.WriteFile(filepath.Join(dir, "strip"), renderFixturePNG(t, image.Pt(1440, 270)), 0600))
	cache := s.Thumbnails(helper, "")
	t.Run("missing workspace", func(t *testing.T) {
		t.Setenv("TMPDIR", filepath.Join(dir, "absent"))
		t.Setenv("RENDER_EXIT", "0")
		if got := cache.Render(t.Context(), ref, true, false); got.Status != "unavailable_renderer" || !strings.Contains(got.Diagnostic, "absent") {
			t.Fatalf("workspace error: %+v", got)
		}
	})
	for _, test := range []struct{ name, exit, status string }{
		{"generic renderer failure", "1", "unavailable_renderer"},
		{"unavailable renderer resources", "2", "unavailable_renderer"},
		{"shader pipeline rejection", "3", "failed_check"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("RENDER_EXIT", test.exit)
			if got := cache.Render(t.Context(), ref, true, true); got.Status != test.status || !strings.Contains(got.Diagnostic, "fixture renderer failure") {
				t.Fatalf("renderer exit %s: %+v", test.exit, got)
			}
		})
	}
	t.Setenv("RENDER_EXIT", "0")
	if got := cache.Render(t.Context(), ref, true, true); got.Status != "ready" {
		t.Fatalf("draw after recovery: %+v", got)
	}
}

func TestThumbnailUnavailableCanRetryWithoutPollingRedraw(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	t.Setenv("FIXTURE", dir)
	helper := testTool(t, `printf x >> "$FIXTURE/calls"; printf 'GPU unavailable\n' >&2; exit 2`)
	cache := s.Thumbnails(helper, "")
	ref := cache.BuiltinThumbnail("opal")
	for _, retry := range []bool{false, false, true} {
		if got := cache.Render(context.Background(), ref, false, retry); got.Status != "unavailable_renderer" || got.Diagnostic == "" {
			t.Fatalf("missing backend: %+v", got)
		}
	}
	assertContents(t, filepath.Join(dir, "calls"), "xx")
}
