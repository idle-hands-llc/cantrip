//go:build linux || darwin

package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestUpdateKeyTightensExistingFileMode(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("hotkey = \"CTRL + SPACE\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpdateKey(path, "asr.remote_api_key", "super-secret"); err != nil {
		t.Fatalf("UpdateKey: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected permissions tightened to 0600, got %04o", mode)
	}
}

func TestUpdateKeyPreservesSymlinkAndConcurrentUpdates(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real-config.toml")
	linkPath := filepath.Join(dir, "config.toml")
	if err := EnsureFile(realPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realPath, linkPath); err != nil {
		t.Fatal(err)
	}

	updateStyleAndModeConcurrently(t, linkPath, "tide")

	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("UpdateKey replaced symlink with a regular file")
	}

	cfg, err := Load(linkPath)
	if err != nil {
		t.Fatalf("Load after concurrent updates: %v", err)
	}
	if cfg.GlowStyle != "tide" || cfg.EffectiveASRMode() != "local" {
		t.Fatalf("lost concurrent update: glow_style=%q asr.mode=%q", cfg.GlowStyle, cfg.EffectiveASRMode())
	}
}

func TestConcurrentFirstRunUpdateKeyWithoutExistingConfig(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")

	updateStyleAndModeConcurrently(t, path, "scope")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load after first-run concurrent UpdateKey: %v", err)
	}
	if cfg.GlowStyle != "scope" || cfg.EffectiveASRMode() != "local" {
		t.Fatalf("lost first-run concurrent edit: glow_style=%q asr.mode=%q", cfg.GlowStyle, cfg.EffectiveASRMode())
	}
}

func updateStyleAndModeConcurrently(t *testing.T, path, style string) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Go(func() { errs <- UpdateKey(path, "glow_style", style) })
	wg.Go(func() { errs <- UpdateKey(path, "asr.mode", "local") })
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent UpdateKey failed: %v", err)
		}
	}
}

func TestUpdateKeyInitializesDanglingRelativeSymlink(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "managed")
	if err := os.Mkdir(targetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "config.toml")
	// Relative symlink pointing to a not-yet-created file inside an existing directory
	if err := os.Symlink(filepath.Join("managed", "real.toml"), linkPath); err != nil {
		t.Fatal(err)
	}

	if err := UpdateKey(linkPath, "glow_style", "sparks"); err != nil {
		t.Fatalf("UpdateKey through dangling relative symlink failed: %v", err)
	}

	// Symlink must remain intact and target file must exist with the updated value
	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("dangling symlink was replaced with a regular file")
	}
	targetFile := filepath.Join(targetDir, "real.toml")
	if _, err := os.Stat(targetFile); err != nil {
		t.Fatalf("expected target file %s to be created: %v", targetFile, err)
	}
	cfg, err := Load(linkPath)
	if err != nil {
		t.Fatalf("Load through symlink: %v", err)
	}
	if cfg.GlowStyle != "sparks" {
		t.Fatalf("got glow_style=%q, want \"sparks\"", cfg.GlowStyle)
	}
}

func TestUpdateKeyThroughSymlinkWithParentTraversal(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	workDir := filepath.Join(dir, "profiles", "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("profiles", "work"), filepath.Join(dir, "current")); err != nil {
		t.Fatal(err)
	}

	// Real target resolved via symlinked directory `current` (profiles/work/.. -> profiles)
	realTarget := filepath.Join(dir, "profiles", "settings.toml")
	if err := os.WriteFile(realTarget, []byte("glow_style = \"horizon\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Distinct file at the lexically collapsed path next to config.toml (must NOT be modified)
	wrongTarget := filepath.Join(dir, "settings.toml")
	if err := os.WriteFile(wrongTarget, []byte("glow_style = \"scope\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	linkPath := filepath.Join(dir, "config.toml")
	if err := os.Symlink("current/../settings.toml", linkPath); err != nil {
		t.Fatal(err)
	}

	if err := UpdateKey(linkPath, "glow_style", "tide"); err != nil {
		t.Fatalf("UpdateKey through symlink with parent traversal: %v", err)
	}

	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced with a regular file")
	}

	// File read through config.toml (and realTarget) must have the update
	cfgShown, err := Load(linkPath)
	if err != nil {
		t.Fatalf("Load(linkPath): %v", err)
	}
	if cfgShown.GlowStyle != "tide" {
		t.Fatalf("config shown via symlink has glow_style=%q, want \"tide\"", cfgShown.GlowStyle)
	}
	cfgReal, err := Load(realTarget)
	if err != nil {
		t.Fatalf("Load(realTarget): %v", err)
	}
	if cfgReal.GlowStyle != "tide" {
		t.Fatalf("real target has glow_style=%q, want \"tide\"", cfgReal.GlowStyle)
	}

	// Lexically collapsed candidate must remain untouched
	cfgWrong, err := Load(wrongTarget)
	if err != nil {
		t.Fatalf("Load(wrongTarget): %v", err)
	}
	if cfgWrong.GlowStyle != "scope" {
		t.Fatalf("wrong candidate was modified: glow_style=%q, want \"scope\"", cfgWrong.GlowStyle)
	}

	// Same symlink shape when target does not yet exist (dangling)
	danglingLink := filepath.Join(dir, "dangling.toml")
	if err := os.Symlink("current/../new-settings.toml", danglingLink); err != nil {
		t.Fatal(err)
	}
	if err := UpdateKey(danglingLink, "glow_style", "sparks"); err != nil {
		t.Fatalf("UpdateKey through dangling traversal symlink: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "profiles", "new-settings.toml")); err != nil {
		t.Fatalf("expected dangling target under profiles/ to be created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "new-settings.toml")); !os.IsNotExist(err) {
		t.Fatalf("unexpected file created at lexically collapsed location: err=%v", err)
	}
}

func TestUpdateKeyRefusesSymlinkIntoMissingDirectory(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	workDir := filepath.Join(dir, "profiles", "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("profiles", "work"), filepath.Join(dir, "current")); err != nil {
		t.Fatal(err)
	}

	linkPath := filepath.Join(dir, "config.toml")
	if err := os.Symlink("current/../fresh/settings.toml", linkPath); err != nil {
		t.Fatal(err)
	}

	if err := UpdateKey(linkPath, "glow_style", "tide"); err == nil {
		t.Fatal("expected UpdateKey to refuse symlink pointing into missing directory")
	}

	// Must not create the lexically collapsed /d/fresh directory or replace the symlink
	if _, err := os.Stat(filepath.Join(dir, "fresh")); !os.IsNotExist(err) {
		t.Fatalf("unexpected lexically collapsed directory created at %s: err=%v", filepath.Join(dir, "fresh"), err)
	}
	info, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink was replaced")
	}
}
