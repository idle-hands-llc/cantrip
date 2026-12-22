package themes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreRefreshAuthorKitRepairsManagedFiles(t *testing.T) {
	s := testStore(t)
	kit := filepath.Join(s.Sources, "cantrip")
	builtinDir := filepath.Join(kit, "builtin")
	guide := filepath.Join(kit, "spec.md")
	agents := filepath.Join(kit, "AGENTS.md")
	readme := filepath.Join(s.Sources, "README.md")
	must(t, os.Mkdir(s.Sources, 0700))
	must(t, os.WriteFile(readme, []byte("my README"), 0600))
	_, err := s.WriteSource("user", []byte(sampleSource))
	must(t, err)
	must(t, s.RefreshAuthorKit(t.Context()))
	assertMode(t, kit, 0700)
	assertMode(t, builtinDir, 0700)
	assertContents(t, guide, Spec())
	instructions, err := os.ReadFile(agents)
	must(t, err)
	for _, phrase := range []string{"theme path", "spec.md", "builtin/", "trusted local GPU code", "theme new", "theme fork", "theme check", "theme render", "theme dev"} {
		if !strings.Contains(string(instructions), phrase) {
			t.Errorf("AGENTS.md missing %q", phrase)
		}
	}
	for _, id := range renderOrder {
		source, err := BuiltinSource(id)
		must(t, err)
		path := filepath.Join(builtinDir, id+".frag")
		assertContents(t, path, string(source))
		assertMode(t, path, 0600)
	}

	// Unchanged content must not even replace the inode, regardless of mtime.
	oldTime := time.Unix(1_600_000_000, 0)
	must(t, os.Chtimes(guide, oldTime, oldTime))
	before, err := os.Stat(guide)
	must(t, err)
	must(t, s.RefreshAuthorKit(t.Context()))
	after, err := os.Stat(guide)
	must(t, err)
	if !os.SameFile(before, after) || !after.ModTime().Equal(oldTime) {
		t.Fatal("unchanged spec was rewritten")
	}

	// A refresh interrupted after ownership is established can leave only a
	// subset of expected files. The next refresh must restore the whole set.
	horizon := filepath.Join(builtinDir, "horizon.frag")
	orbit := filepath.Join(builtinDir, "orbit.frag")
	must(t, os.WriteFile(guide, []byte("old guide"), 0600))
	staged := filepath.Join(kit, ".cantrip-"+strings.Repeat("A", 26))
	must(t, os.Link(guide, staged)) // Interruption after link, before staging cleanup.
	original := filepath.Join(t.TempDir(), "original.frag")
	must(t, os.Remove(horizon))
	must(t, os.WriteFile(original, []byte("old example"), 0600))
	must(t, os.Link(original, horizon))
	must(t, os.Remove(orbit))
	must(t, os.Remove(agents))
	other := filepath.Join(builtinDir, "personal.frag")
	must(t, os.WriteFile(other, []byte(sampleSource), 0600))
	must(t, s.RefreshAuthorKit(t.Context()))
	assertContents(t, guide, Spec())
	assertContents(t, staged, "old guide")
	assertContents(t, original, "old example")
	assertContents(t, agents, string(instructions))
	for _, id := range []string{"horizon", "orbit"} {
		source, err := BuiltinSource(id)
		must(t, err)
		assertContents(t, filepath.Join(builtinDir, id+".frag"), string(source))
	}
	assertContents(t, other, sampleSource)
	assertContents(t, readme, "my README")
	rows, err := s.Discover()
	must(t, err)
	if len(rows) != 1 || rows[0].ID != "custom/user" {
		t.Fatalf("kit examples leaked into discovery: %v", rows)
	}
	if _, err := os.Stat(s.Cache); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("kit unexpectedly touched cache: %v", err)
	}
}

func TestStoreRefreshAuthorKitPreservesCaseAlias(t *testing.T) {
	s := testStore(t)
	must(t, s.RefreshAuthorKit(t.Context()))
	kit := filepath.Join(s.Sources, "cantrip")
	guide := filepath.Join(kit, "spec.md")
	alias := filepath.Join(kit, "SPEC.md")
	must(t, os.Remove(guide))
	must(t, os.WriteFile(alias, []byte("personal spec"), 0600))
	_, statErr := os.Lstat(guide)
	err := s.RefreshAuthorKit(t.Context())
	if errors.Is(statErr, os.ErrNotExist) {
		must(t, err) // Case-sensitive volumes can publish a distinct canonical file.
		assertContents(t, guide, Spec())
	} else {
		must(t, statErr)
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("refresh should report a case collision, got %v", err)
		}
	}
	assertContents(t, alias, "personal spec")
}

func TestStoreRefreshAuthorKitPreservesUnownedDirectory(t *testing.T) {
	for _, name := range []string{"empty interrupted creation", "personal directory", "symlink"} {
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			kit := filepath.Join(s.Sources, "cantrip")
			outside := t.TempDir()
			must(t, os.Mkdir(s.Sources, 0700))
			if name == "symlink" {
				must(t, os.Symlink(outside, kit))
			} else {
				must(t, os.Mkdir(kit, 0700))
				if name == "personal directory" {
					must(t, os.WriteFile(filepath.Join(kit, "spec.md"), []byte("personal spec"), 0600))
				}
			}
			if err := s.RefreshAuthorKit(t.Context()); err == nil || !strings.Contains(err.Error(), kit) {
				t.Fatalf("expected a conflict at %s, got %v", kit, err)
			}
			switch name {
			case "empty interrupted creation":
				assertEmptyDir(t, kit)
			case "personal directory":
				assertContents(t, filepath.Join(kit, "spec.md"), "personal spec")
			case "symlink":
				assertEmptyDir(t, outside)
			}
			must(t, os.Rename(kit, kit+"-saved"))
			must(t, s.RefreshAuthorKit(t.Context()))
			assertContents(t, filepath.Join(kit, "spec.md"), Spec())
		})
	}
}

func TestStoreRefreshAuthorKitPreservesManagedPathCollisions(t *testing.T) {
	for _, tc := range []struct{ name, leaf string }{
		{"file symlink", "spec.md"},
		{"directory symlink", "builtin"},
		{"marker symlink", authorKitOwnerLeaf},
		{"unowned builtin directory", "builtin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			must(t, s.RefreshAuthorKit(t.Context()))
			path := filepath.Join(s.Sources, "cantrip", tc.leaf)
			must(t, os.Rename(path, path+"-saved"))
			outside := t.TempDir()
			protected := filepath.Join(outside, "horizon.frag")
			must(t, os.WriteFile(protected, []byte("protected"), 0600))
			switch tc.name {
			case "file symlink":
				must(t, os.Symlink(protected, path))
			case "directory symlink":
				must(t, os.Symlink(outside, path))
			case "marker symlink":
				must(t, os.Symlink(filepath.Base(path)+"-saved", path))
			case "unowned builtin directory":
				must(t, os.Mkdir(path, 0700))
				must(t, os.WriteFile(filepath.Join(path, "horizon.frag"), []byte("personal example"), 0600))
			}
			info, err := os.Lstat(path)
			must(t, err)
			conflict := path
			if tc.name == "marker symlink" {
				conflict = filepath.Dir(path)
			}
			if err := s.RefreshAuthorKit(t.Context()); err == nil || !strings.Contains(err.Error(), conflict) {
				t.Fatalf("expected a conflict at %s, got %v", conflict, err)
			}
			after, err := os.Lstat(path)
			must(t, err)
			if !os.SameFile(info, after) {
				t.Fatal("conflicting entry was replaced")
			}
			assertContents(t, protected, "protected")
			if tc.name == "unowned builtin directory" {
				assertContents(t, filepath.Join(path, "horizon.frag"), "personal example")
			}
			must(t, os.Rename(path, path+"-conflict"))
			if tc.name == "marker symlink" {
				must(t, os.Rename(path+"-saved", path))
			}
			must(t, s.RefreshAuthorKit(t.Context()))
		})
	}
}
