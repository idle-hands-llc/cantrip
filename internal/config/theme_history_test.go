package config

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestConcurrentGlowStyleSavesKeepEveryAddition(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	ids := []string{"custom/a", "custom/b", "custom/c", "custom/d", "custom/e"}
	var writes sync.WaitGroup
	for _, id := range ids {
		writes.Go(func() {
			if err := UpdateKey(path, "glow_style", id); err != nil {
				t.Errorf("save %s: %v", id, err)
			}
		})
	}
	writes.Wait()
	got := ThemeHistory()
	slices.Sort(got)
	if !slices.Equal(got, ids) {
		t.Fatalf("history lost saves: %v, want %v", got, ids)
	}
}

func TestChoosingAListedThemeKeepsTheShortListOrder(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	choose := func(id string) []string {
		t.Helper()
		if err := UpdateKey(path, "glow_style", id); err != nil {
			t.Fatal(err)
		}
		return ShortThemes(id, ThemeHistory(), validGlowStyle)
	}
	want := []string{"tesla", "horizon", "orbit", "prism", "opal", "notch", "scope"}
	if got := choose("tesla"); !slices.Equal(got, want) { // Not listed yet, so it joins at the front.
		t.Fatalf("after a gallery choice: %v, want %v", got, want)
	}
	for _, id := range want {
		if got := choose(id); !slices.Equal(got, want) {
			t.Fatalf("choosing %s moved the list: %v, want %v", id, got, want)
		}
	}
}

func TestShortThemesSkipsUnavailableAndIncludesCurrent(t *testing.T) {
	available := func(id string) bool { return id != "custom/deleted" && id != "horizon" }
	got := ShortThemes("console", []string{"opal", "custom/deleted", "opal"}, available)
	if want := []string{"console", "opal", "orbit", "prism", "notch", "scope", "lissajous"}; !slices.Equal(got, want) {
		t.Fatalf("short list: %v, want %v", got, want)
	}
}

func TestThemeHistoryFollowsSuccessfulPersistence(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, id := range []string{"tesla", "custom/trace"} {
		if err := UpdateKey(path, "glow_style", id); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"custom/trace", "tesla"}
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
	if err := UpdateKey(path, "glow_style", "console"); err != nil {
		t.Fatalf("corrupt history broke selection: %v", err)
	}
	if got := ThemeHistory(); !slices.Equal(got, []string{"console"}) {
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
