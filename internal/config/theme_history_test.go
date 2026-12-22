package config

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestConcurrentGlowStyleSavesKeepCurrentFirstInHistory(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	ids := []string{"orbit", "prism", "opal", "scope", "sparks", "horizon", "tesla"}
	var writes sync.WaitGroup
	for _, id := range ids {
		writes.Go(func() {
			if err := UpdateKey(path, "glow_style", id); err != nil {
				t.Errorf("save %s: %v", id, err)
			}
		})
	}
	writes.Wait()
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := ThemeHistory()
	if len(got) != len(ids) || got[0] != cfg.GlowStyle {
		t.Fatalf("MRU %v disagrees with persisted choice %q", got, cfg.GlowStyle)
	}
	slices.Sort(got)
	slices.Sort(ids)
	if !slices.Equal(got, ids) {
		t.Fatalf("MRU lost saves: %v, want %v", got, ids)
	}
}

func TestThemeHistoryFollowsSuccessfulPersistence(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, id := range []string{"orbit", "custom/trace", "prism", "orbit"} {
		if err := UpdateKey(path, "glow_style", id); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"orbit", "prism", "custom/trace"}
	if got := ThemeHistory(); !slices.Equal(got, want) {
		t.Fatalf("persisted history: %v, want %v", got, want)
	}
	if err := UpdateKey(path, "glow_style", "not-a-style"); err == nil {
		t.Fatal("invalid style was saved")
	}
	if got := ThemeHistory(); !slices.Equal(got, want) {
		t.Fatalf("failed save changed history: %v", got)
	}
	if err := os.WriteFile(filepath.Join(StateDir(), "theme-history.json"), []byte(`["]`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := ThemeHistory(); len(got) != 0 {
		t.Fatalf("invalid history was used: %v", got)
	}
	if err := UpdateKey(path, "glow_style", "opal"); err != nil {
		t.Fatalf("corrupt history broke selection: %v", err)
	}
	if got := ThemeHistory(); !slices.Equal(got, []string{"opal"}) {
		t.Fatalf("history failed to recover: %v", got)
	}
	if err := os.Remove(themeHistoryPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(themeHistoryPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := UpdateKey(path, "glow_style", "scope"); err != nil {
		t.Fatalf("history write failure broke selection: %v", err)
	}
	if cfg, err := Load(path); err != nil || cfg.GlowStyle != "scope" {
		t.Fatalf("config was not saved: %q, %v", cfg.GlowStyle, err)
	}
}
