package themes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

const sampleSource = "vec4 render(Shape s) { return vec4(1); }\n"

func TestStoreDiscoveryAndAuthoring(t *testing.T) {
	s := testStore(t)
	if rows, err := s.Discover(); len(rows) != 0 || err != nil {
		t.Fatalf("missing root: %v, %v", rows, err)
	}
	if _, err := os.Stat(s.SourceDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("discovery created the source directory")
	}
	for _, slug := range []string{"z-2", "pulse-blue", "a", "pulse", "0"} {
		if _, err := s.WriteSource(slug, []byte("broken GLSL is still discoverable")); err != nil {
			t.Fatal(err)
		}
	}
	for _, slug := range []string{"../outside", "UPPER", "-leading", "x/y", strings.Repeat("a", 33)} {
		if _, err := s.WriteSource(slug, []byte(sampleSource)); err == nil {
			t.Fatalf("accepted invalid slug %q", slug)
		}
	}
	path := filepath.Join(s.SourceDir(), "a.frag")
	if _, err := s.WriteSource("a", []byte(sampleSource)); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrote existing source: %v", err)
	}
	must(t, os.Symlink(path, filepath.Join(s.SourceDir(), "linked.frag")))
	must(t, os.Mkdir(filepath.Join(s.SourceDir(), "directory.frag"), 0700))
	must(t, syscall.Mkfifo(filepath.Join(s.SourceDir(), "pipe.frag"), 0600))
	must(t, os.WriteFile(filepath.Join(s.SourceDir(), "Upper.frag"), []byte(sampleSource), 0600))
	must(t, os.WriteFile(filepath.Join(s.SourceDir(), ".interrupted"), []byte(sampleSource), 0600))
	rows, err := s.Discover()
	must(t, err)
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.ID)
		if !filepath.IsAbs(row.SourcePath) || filepath.Dir(row.SourcePath) != s.SourceDir() {
			t.Fatalf("unsafe source row: %+v", row)
		}
	}
	if !reflect.DeepEqual(ids, []string{"custom/0", "custom/a", "custom/pulse", "custom/pulse-blue", "custom/z-2"}) {
		t.Fatalf("custom IDs = %v", ids)
	}
	for _, slug := range []string{"linked", "directory", "pipe", "upper"} {
		if _, err := s.ReadSource(slug); err == nil {
			t.Fatalf("read invalid source %q", slug)
		}
	}
	assertMode(t, s.SourceDir(), 0700)
	assertMode(t, path, 0600)
	if _, err := os.Stat(filepath.Join(s.SourceDir(), "README.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("source write unexpectedly generated documentation")
	}
}

func TestReadSourceFileRejectsSymlinks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "real", "nested")
	must(t, os.MkdirAll(dir, 0700))
	path := filepath.Join(dir, "tone.frag")
	must(t, os.WriteFile(path, []byte(sampleSource), 0600))
	leafLink := filepath.Join(dir, "alias.frag")
	parentLink := filepath.Join(base, "alias")
	must(t, os.Symlink(path, leafLink))
	must(t, os.Symlink(filepath.Dir(dir), parentLink))

	if data, err := ReadSourceFile(path); string(data) != sampleSource || err != nil {
		t.Fatalf("real source: %q, %v", data, err)
	}
	for _, path := range []string{leafLink, filepath.Join(parentLink, "nested", "tone.frag")} {
		if _, err := ReadSourceFile(path); err == nil {
			t.Fatalf("ReadSourceFile accepted symlink in %s", path)
		} else {
			t.Log(err)
		}
	}
}

func TestStoreReadSourceRejectsCaseMismatch(t *testing.T) {
	s := testStore(t)
	_, err := s.WriteSource("upper", []byte(sampleSource))
	must(t, err)
	if data, err := s.ReadSource("upper"); string(data) != sampleSource || err != nil {
		t.Fatalf("ReadSource with matching spelling = %q, %v", data, err)
	}
	// The lowercase path opens, but the directory reports only Upper.frag.
	s.sourceDirFS = fstest.MapFS{"Upper.frag": {Data: []byte(sampleSource)}}
	if rows, err := s.Discover(); len(rows) != 0 || err != nil {
		t.Fatalf("discovered uppercase source: %v, %v", rows, err)
	}
	if data, err := s.ReadSource("upper"); data != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadSource with mismatched spelling = %q, %v", data, err)
	}
}

func TestWriteSourceConcurrent(t *testing.T) {
	s := testStore(t)
	type result struct {
		source string
		err    error
	}
	results := make(chan result, 2)
	for _, name := range []string{"first", "second"} {
		go func() {
			source := sampleSource + "// " + name + "\n"
			_, err := s.WriteSource("same", []byte(source))
			results <- result{source, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || !errors.Is(b.err, os.ErrExist) {
		t.Fatalf("concurrent writes: %v, %v", a.err, b.err)
	}
	assertContents(t, filepath.Join(s.Sources, "same.frag"), a.source)
}

func TestStoreGuidePreservesUserFiles(t *testing.T) {
	s := testStore(t)
	guide := filepath.Join(s.SourceDir(), "README.md")
	must(t, os.Mkdir(s.SourceDir(), 0700))
	must(t, os.WriteFile(guide, []byte("handwritten"), 0600))
	must(t, s.EnsureGuide())
	assertContents(t, guide, "handwritten")
	must(t, os.Remove(guide))
	must(t, s.EnsureGuide())
	assertContents(t, guide, Spec())
	assertMode(t, guide, 0600)
	must(t, os.WriteFile(guide, []byte(Spec()+"\nmy notes\n"), 0600))
	must(t, s.EnsureGuide())
	assertContents(t, guide, Spec()+"\nmy notes\n")
	must(t, os.Remove(guide))
	outside := filepath.Join(t.TempDir(), "protected")
	must(t, os.WriteFile(outside, []byte("protected"), 0600))
	must(t, os.Symlink(outside, guide))
	if err := s.EnsureGuide(); err == nil {
		t.Fatal("accepted symlink guide")
	}
	assertContents(t, outside, "protected")
}

func TestStoreRejectsUnsafeRoots(t *testing.T) {
	s := testStore(t)
	outside := t.TempDir()
	must(t, os.Symlink(outside, s.SourceDir()))
	if _, err := s.WriteSource("test", []byte(sampleSource)); err == nil {
		t.Fatal("wrote through symlink source root")
	}
	alias := filepath.Join(filepath.Dir(s.SourceDir()), "alias")
	must(t, os.Symlink(outside, alias))
	linkedParent := Store{Sources: filepath.Join(alias, "sources"), Cache: s.Cache}
	if _, err := linkedParent.WriteSource("test", []byte(sampleSource)); err == nil {
		t.Fatal("wrote through symlink ancestor")
	}
	assertEmptyDir(t, outside)
	must(t, os.Remove(s.SourceDir()))
	_, err := s.WriteSource("test", []byte(sampleSource))
	must(t, err)
	must(t, os.Symlink(outside, s.Cache))
	if _, err := s.Prepare(context.Background(), QSB, "test"); err == nil {
		t.Fatal("accepted symlink cache root")
	}
	assertEmptyDir(t, outside)
	for _, roots := range []Store{
		{Sources: s.Cache, Cache: s.Cache},
		{Sources: s.Cache, Cache: filepath.Join(s.Cache, "derived")},
		{Sources: filepath.Join(s.Cache, "editable"), Cache: s.Cache},
	} {
		if _, err := roots.WriteSource("test", []byte(sampleSource)); err == nil {
			t.Fatal("overlapping roots were accepted")
		}
	}
}

func TestPrepareDeduplicatesAndInvalidates(t *testing.T) {
	s := testStore(t)
	path, err := s.WriteSource("pulse", []byte(sampleSource))
	must(t, err)
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CALLS", calls)
	tool := testTool(t, `printf 1 >> "$CALLS"; cp "$9" "$8"`)
	t.Setenv("CANTRIP_QSB", tool)
	const writers = 8
	artifacts := make([]*Artifact, writers)
	var group sync.WaitGroup
	for i := range artifacts {
		group.Go(func() {
			a, err := s.Prepare(context.Background(), QSB, "pulse")
			if err != nil {
				t.Error(err)
			}
			artifacts[i] = a
		})
	}
	group.Wait()
	if t.Failed() {
		t.FailNow()
	}
	leaf := artifacts[0].Leaf
	for _, a := range artifacts {
		if a.Leaf != leaf || !ValidArtifactLeaf(QSB, a.Leaf) {
			t.Fatalf("inconsistent artifact: %q", a.Leaf)
		}
		must(t, a.Close())
	}
	assertContents(t, calls, "1")
	assertMode(t, s.Cache, 0700)
	assertMode(t, filepath.Join(s.Cache, leaf), 0600)

	must(t, os.WriteFile(path, []byte(sampleSource+"// new revision\n"), 0600))
	changed, err := s.Prepare(context.Background(), QSB, "pulse")
	must(t, err)
	defer changed.Close()
	must(t, os.WriteFile(tool, []byte("#!/bin/sh\nprintf 2 >> \"$CALLS\"; cp \"$9\" \"$8\"\n"), 0700))
	rebuilt, err := s.Prepare(context.Background(), QSB, "pulse")
	must(t, err)
	defer rebuilt.Close()
	if leaf == changed.Leaf || changed.Leaf == rebuilt.Leaf {
		t.Fatal("source or compiler change reused old key")
	}
	assertContents(t, calls, "112")
}

func TestPrepareDoesNotPublishFailureOrSupersededSource(t *testing.T) {
	s := testStore(t)
	path, err := s.WriteSource("pulse", []byte(sampleSource))
	must(t, err)
	log := filepath.Join(t.TempDir(), "started")
	t.Setenv("STARTED", log)
	t.Setenv("CANTRIP_QSB", testTool(t, `printf started > "$STARTED"; while [ ! -f "$STARTED.release" ]; do sleep .02; done; cp "$9" "$8"`))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		a, err := s.Prepare(ctx, QSB, "pulse")
		if a != nil {
			a.Close()
		}
		done <- err
	}()
	for {
		if _, err := os.Stat(log); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("compiler did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// An editor briefly saves a truncated revision before finishing the file.
	must(t, os.Truncate(path, 0))
	must(t, os.WriteFile(log+".release", nil, 0600))
	if err := <-done; !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("obsolete result = %v", err)
	}
	assertEmptyDir(t, s.Cache)

	must(t, os.WriteFile(path, []byte(sampleSource), 0600))
	for _, tc := range []struct{ name, tool, want string }{
		{"unavailable", filepath.Join(t.TempDir(), "missing"), "CANTRIP_QSB"},
		{"bad shader", testTool(t, `printf 'partial artifact' > "$8"; exit 1`), "exit status"},
		{"timeout", testTool(t, `exec sleep 30`), "deadline"},
		{"symlink product", testTool(t, `ln -s "$9" "$8"`), "nonregular"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CANTRIP_QSB", tc.tool)
			ctx := context.Background()
			if tc.name == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 300*time.Millisecond)
				defer cancel()
			}
			if a, err := s.Prepare(ctx, QSB, "pulse"); a != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Prepare = %+v, %v", a, err)
			}
			assertEmptyDir(t, s.Cache)
		})
	}
}

func TestPreparePrunesWithoutRemovingPinnedArtifacts(t *testing.T) {
	s := testStore(t)
	path, err := s.WriteSource("pulse", []byte(sampleSource))
	must(t, err)
	t.Setenv("CANTRIP_QSB", testTool(t, `printf baked > "$8"`))
	prepare := func() *Artifact {
		t.Helper()
		a, err := s.Prepare(context.Background(), QSB, "pulse")
		must(t, err)
		return a
	}
	good := prepare()
	defer good.Close()
	staged := filepath.Join(s.Cache, ".cantrip-"+strings.Repeat("T", 26))
	must(t, os.WriteFile(staged, []byte("interrupted artifact publish"), 0600))
	for i := range maxCachedArtifacts + 2 {
		must(t, os.WriteFile(path, fmt.Appendf(nil, "%s// revision %d\n", sampleSource, i), 0600))
		must(t, prepare().Close())
	}
	entries, err := os.ReadDir(s.Cache)
	must(t, err)
	if len(entries) != maxCachedArtifacts {
		t.Fatalf("cache contains %d entries", len(entries))
	}
	assertContents(t, filepath.Join(s.Cache, good.Leaf), "baked")
	must(t, os.Remove(filepath.Join(s.Cache, good.Leaf)))
	must(t, os.Symlink(path, filepath.Join(s.Cache, good.Leaf)))
	for _, leaf := range []string{good.Leaf, "../" + good.Leaf, filepath.Join(s.Cache, good.Leaf)} {
		if a, err := s.OpenArtifact(context.Background(), QSB, leaf); a != nil || err == nil {
			t.Fatalf("accepted unsafe artifact %q: %+v, %v", leaf, a, err)
		}
	}
	must(t, os.WriteFile(path, []byte(sampleSource), 0600))
	if a, err := s.Prepare(context.Background(), QSB, "pulse"); a != nil || err == nil {
		t.Fatalf("overwrote symlink artifact: %+v, %v", a, err)
	}
	assertContents(t, path, sampleSource)
}

func testStore(t *testing.T) Store {
	t.Helper()
	base := t.TempDir()
	return Store{Sources: filepath.Join(base, "sources"), Cache: filepath.Join(base, "cache")}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %o, want %o", path, got, want)
	}
}

func assertContents(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	if string(data) != want {
		t.Fatalf("%s = %q, want %q", path, data, want)
	}
}
