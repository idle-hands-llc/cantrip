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
	for _, id := range ids {
		if !slices.Contains(got, id) {
			t.Fatalf("history lost %s: %v", id, got)
		}
	}
}

func TestChoosingAListedThemeKeepsTheShortListOrder(t *testing.T) {
	for _, test := range []struct{ name, config, history, override string }{
		{"new user", "", "", ""},
		{"theme set by hand", "glow_style = 'tesla'\n", "", ""},
		{"environment override", "glow_style = 'tesla'\n", "", "console"},
		{"saved theme was deleted", "", `["custom/deleted","console"]`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			clearCantripEnv(t)
			t.Setenv("CANTRIP_THEMES_DIR", t.TempDir())
			t.Setenv("CANTRIP_GLOW_STYLE", test.override)
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(test.config), 0o600); err != nil {
				t.Fatal(err)
			}
			if test.history != "" {
				if err := os.MkdirAll(StateDir(), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(themeHistoryPath(), []byte(test.history), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			list := func() []string {
				t.Helper()
				cfg, err := Load(path)
				if err != nil {
					t.Fatal(err)
				}
				return ShortThemes(cfg.GlowStyle, ThemeHistory(), func(id string) bool { return slices.Contains(GlowStyles, id) })
			}
			choose := func(id string) {
				t.Helper()
				if err := UpdateKey(path, "glow_style", id); err != nil {
					t.Fatal(err)
				}
			}
			want := list()
			for _, id := range slices.Backward(want) {
				if choose(id); !slices.Equal(list(), want) {
					t.Fatalf("choosing %s moved the list: %v, want %v", id, list(), want)
				}
			}
			if choose(NoGlow); !slices.Equal(ShortThemes(want[0], ThemeHistory(), func(id string) bool { return slices.Contains(GlowStyles, id) }), want) {
				t.Fatalf("turning the glow off moved the list: %v", ThemeHistory())
			}
			choose(want[0])
			choose("viewfinder") // From the gallery, so it joins at the front.
			if got := list(); got[0] != "viewfinder" || !slices.Equal(got[1:], want[:6]) {
				t.Fatalf("after a gallery choice: %v, was %v", got, want)
			}
			if test.history != "" && !slices.Contains(ThemeHistory(), "custom/deleted") {
				t.Fatal("a theme with a missing source was forgotten")
			}
		})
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
	want := ThemeHistory()
	if len(want) < 2 || !slices.Equal(want[:2], []string{"custom/trace", "tesla"}) {
		t.Fatalf("persisted history: %v", want)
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
	if got := ThemeHistory(); len(got) == 0 || got[0] != "console" {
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
