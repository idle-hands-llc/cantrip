package hypr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedLuaRefusesUnownedContents(t *testing.T) {
	for _, kind := range []string{"personal file", "edited generated file", "symlink", "hard link"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			cli, owner := filepath.Join(dir, "cli"), filepath.Join(dir, "setup-hypr-lua")
			binding := ManagedLua{Path: filepath.Join(dir, "generated.lua"), Owner: owner, CLI: cli}
			target := filepath.Join(dir, "personal.lua")
			personal := "-- personal configuration\n"
			if kind == "edited generated file" {
				personal = RenderHyprLua("CTRL + SPACE", cli) + personal
			}
			if err := os.WriteFile(target, []byte(personal), 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(target, binding.Path)
			case "hard link":
				err = os.Link(target, binding.Path)
			default:
				err = os.WriteFile(binding.Path, []byte(personal), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(binding.Path, owner); err != nil {
				t.Fatal(err)
			}
			if _, err := binding.Sync("CTRL + SPACE", false); err == nil || !strings.Contains(err.Error(), "move") {
				t.Fatalf("sync did not explain the conflict: %v", err)
			}
			if err := binding.Remove(); err == nil {
				t.Fatal("removal did not refuse the conflict")
			}
			if got, err := os.ReadFile(binding.Path); err != nil || string(got) != personal {
				t.Fatalf("the conflict or its target changed: %v", err)
			}
			if kind == "symlink" {
				if got, err := os.Readlink(binding.Path); err != nil || got != target {
					t.Fatalf("the symlink changed: %q, %v", got, err)
				}
			}
		})
	}
}

func TestManagedLuaUpdatesUnmodifiedLegacyBinding(t *testing.T) {
	dir := t.TempDir()
	binding := ManagedLua{Path: filepath.Join(dir, "generated.lua"), Owner: filepath.Join(dir, "setup-hypr-lua"), CLI: filepath.Join(dir, "cli")}
	if err := os.Symlink(binding.Path, binding.Owner); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binding.Path, []byte(RenderHyprLua("CTRL + SPACE", binding.CLI)), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := binding.Sync("CTRL + RETURN", false); err != nil || !changed {
		t.Fatalf("legacy update: %t, %v", changed, err)
	}
	if err := binding.Check("CTRL + RETURN"); err != nil {
		t.Fatal(err)
	}
	if err := binding.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(binding.Path); !os.IsNotExist(err) {
		t.Fatalf("generated Lua was not removed: %v", err)
	}
}

func TestManagedLuaWorksThroughLinkedConfigFolders(t *testing.T) {
	for _, link := range []string{"config", "config/cantrip"} {
		t.Run(link, func(t *testing.T) {
			dir := t.TempDir()
			dotfiles := filepath.Join(dir, "dotfiles")
			if err := os.MkdirAll(dotfiles, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, link)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dotfiles, filepath.Join(dir, link)); err != nil {
				t.Fatal(err)
			}
			binding := ManagedLua{Path: filepath.Join(dir, "config/cantrip/hypr.lua"), Owner: filepath.Join(dir, "setup-hypr-lua"), CLI: filepath.Join(dir, "cli")}
			if err := binding.Install("CTRL + SPACE", true, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			if err := binding.Check("CTRL + SPACE"); err != nil {
				t.Fatal(err)
			}
			if err := binding.Remove(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(binding.Path); !os.IsNotExist(err) {
				t.Fatalf("generated Lua was not removed: %v", err)
			}
			if target, err := os.Readlink(filepath.Join(dir, link)); err != nil || target != dotfiles {
				t.Fatalf("the config link changed: %q, %v", target, err)
			}
		})
	}
}
