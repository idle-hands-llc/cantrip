package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func clearCantripEnv(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, k := range []string{
		"CANTRIP_HOTKEY", "CANTRIP_ENDPOINT", "CANTRIP_MODEL", "CANTRIP_LANGUAGE",
		"CANTRIP_GLOW_TARGET", "CANTRIP_GLOW_STYLE", "CANTRIP_PASTE_MODE",
		"CANTRIP_ASR_MODE", "CANTRIP_ASR_PREFER",
		"CANTRIP_LOCAL_ENDPOINT", "CANTRIP_LOCAL_MODEL",
		"CANTRIP_REMOTE_ENDPOINT", "CANTRIP_REMOTE_MODEL",
	} {
		t.Setenv(k, "")
	}
}

func TestEnsureLoadAndUpdateKey(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	externalHistory := themeHistoryPath()
	const existingHistory = `["orbit"]`
	if err := os.MkdirAll(filepath.Dir(externalHistory), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(externalHistory, []byte(existingHistory), 0600); err != nil {
		t.Fatal(err)
	}
	clearCantripEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	if err := EnsureFile(path); err != nil {
		t.Fatalf("EnsureFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", mode)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GlowStyle != "horizon" || cfg.GlowTarget != "window" || cfg.PostProcess.MaxTokens != 4096 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.PostProcess.Enabled || cfg.PostProcess.Endpoint != "https://openrouter.ai/api/v1/responses" {
		t.Fatalf("cleanup must default to disabled at the public OpenRouter endpoint: %+v", cfg.PostProcess)
	}

	if err := UpdateKey(path, "glow_style", "scope"); err != nil {
		t.Fatalf("UpdateKey glow_style: %v", err)
	}
	if data, err := os.ReadFile(externalHistory); err != nil || string(data) != existingHistory {
		t.Errorf("isolated save changed external history: %s, %v", data, err)
	}
	if got := ThemeHistory(); !reflect.DeepEqual(got, []string{"scope"}) {
		t.Errorf("isolated history: %v, want [scope]", got)
	}
	if err := UpdateKey(path, "sounds", "false"); err != nil {
		t.Fatalf("UpdateKey sounds: %v", err)
	}
	if err := UpdateKey(path, "postprocess.enabled", "true"); err != nil {
		t.Fatalf("UpdateKey postprocess.enabled: %v", err)
	}
	if err := UpdateKey(path, "postprocess.model", "gpt-4o-mini"); err != nil {
		t.Fatalf("UpdateKey postprocess.model: %v", err)
	}

	cfg2, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if cfg2.GlowStyle != "scope" || cfg2.Sounds || !cfg2.PostProcess.Enabled || cfg2.PostProcess.Model != "gpt-4o-mini" {
		t.Fatalf("updates not persisted: %+v", cfg2)
	}

	if err := UpdateKey(path, "asr.mode", "local"); err != nil {
		t.Fatalf("UpdateKey asr.mode: %v", err)
	}
	if err := UpdateKey(path, "asr.prefer", "local"); err != nil {
		t.Fatalf("UpdateKey asr.prefer: %v", err)
	}
	cfg3, err := Load(path)
	if err != nil {
		t.Fatalf("reload asr: %v", err)
	}
	if cfg3.EffectiveASRMode() != "local" || cfg3.EffectiveASRPrefer() != "local" {
		t.Fatalf("asr updates not persisted: %+v", cfg3.ASR)
	}
	if err := UpdateKey(path, "asr.mode", "invalid"); err == nil {
		t.Fatal("expected error for invalid asr.mode")
	}
	if err := UpdateKey(path, "glow_style", "bogus"); err == nil {
		t.Fatal("expected error for invalid glow_style")
	}
}

func TestUpdateKeyClearsPostprocessModels(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[postprocess]\nmodel = 'default'\nmodels = ['primary']\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpdateKey(path, "postprocess.models", ""); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || len(cfg.PostProcess.Models) != 0 || cfg.PostProcess.ResolvedModel() != "default" {
		t.Fatalf("expected no model overrides and default model, got %+v: %v", cfg.PostProcess, err)
	}
}

func TestLoadASRChunkSeconds(t *testing.T) {
	clearCantripEnv(t)
	for _, tc := range []struct {
		name, setting string
		want          int
	}{
		{name: "omitted", want: 60},
		{"minimum", "chunk_seconds = 10\n", 10},
		{"maximum", "chunk_seconds = 300\n", 300},
		{"below minimum", "chunk_seconds = 9\n", 0},
		{"above maximum", "chunk_seconds = 301\n", 0},
		{"explicit zero", "chunk_seconds = 0\n", 0},
		{"negative", "chunk_seconds = -30\n", 0},
		{"float", "chunk_seconds = 30.0\n", 0},
		{"string", "chunk_seconds = '30'\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			const section = "[asr]\nmode = 'remote'\n"
			raw := section + tc.setting
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if tc.want == 0 {
				if err == nil {
					t.Fatalf("Load accepted %s", tc.setting)
				}
			} else if err != nil || cfg.ASR.ChunkSeconds != tc.want {
				t.Fatalf("Load chunk_seconds = %d, %v; want %d", cfg.ASR.ChunkSeconds, err, tc.want)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != raw {
				t.Fatalf("Load rewrote config: %v", err)
			}
		})
	}
}

func TestUpdateKeyASRChunkSeconds(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	const key = "asr.chunk_seconds"
	if err := UpdateKey(path, key, "0"); err == nil {
		t.Fatal("invalid update succeeded")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid update created config: %v", err)
	}
	if err := UpdateKey(path, key, "30"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "\nchunk_seconds = 30\n") {
		t.Fatalf("expected unquoted integer in config: %v", err)
	}
	for _, invalid := range []string{"9", "301", "0", "-30", "30.0", "30.5", "\"30\""} {
		if err := UpdateKey(path, key, invalid); err == nil {
			t.Errorf("invalid update %q succeeded", invalid)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != string(raw) {
			t.Fatalf("invalid update %q rewrote the config: %v", invalid, err)
		}
	}
	cfg, err := Load(path)
	if err != nil || cfg.ASR.ChunkSeconds != 30 {
		t.Fatalf("reload chunk_seconds = %d, %v; want 30", cfg.ASR.ChunkSeconds, err)
	}
}

func TestLegacyEndpointBackwardCompatible(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	raw := `
hotkey = "CTRL + SPACE"
endpoint = "https://legacy.example/v1/audio/transcriptions"
model = "legacy-parakeet"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	ep, model, _ := cfg.ResolvedRemoteASR()
	if cfg.EffectiveASRMode() != "auto" || ep != "https://legacy.example/v1/audio/transcriptions" || model != "legacy-parakeet" {
		t.Fatalf("legacy remote resolution failed: ep=%q model=%q", ep, model)
	}
	localEp, _ := cfg.ResolvedLocalASR()
	if localEp == "" {
		t.Fatal("expected default local ASR endpoint")
	}
}

func TestLoadLegacyCleanupWithoutRewriting(t *testing.T) {
	clearCantripEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	const raw = `[postprocess]
enabled = true
model = "fallback"
models = ["", " "]
bench_interval_min = "ignored"
hedge_ms = "ignored"
max_tokens = 512
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.PostProcess.Enabled || cfg.PostProcess.ResolvedModel() != "fallback" || cfg.PostProcess.MaxTokens != 512 {
		t.Errorf("legacy settings not preserved: %+v", cfg.PostProcess)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != raw {
		t.Fatalf("Load changed the existing config: %v", err)
	}
}

func TestDefaultConfigTemplateMatchesStandaloneExample(t *testing.T) {
	example, err := os.ReadFile("../../config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	if string(example) != DefaultConfigTemplate {
		t.Error("embedded config and standalone example differ")
	}
}

func TestResolveEditorCommand(t *testing.T) {
	got := ResolveEditorCommand("omarchy-launch-editor --inline", "/tmp/config.toml")
	want := []string{"omarchy-launch-editor", "--inline", "/tmp/config.toml"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := ResolveEditorCommand("", "/tmp/c"); !reflect.DeepEqual(got, []string{"nvim", "/tmp/c"}) {
		t.Fatalf("fallback failed: %v", got)
	}
}

func TestEnsureFilePlatformDefaultAndLegacyEndpointEdit(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := EnsureFile(path); err != nil {
		t.Fatalf("EnsureFile: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got, want := cfg.EffectiveASRPrefer(), platform.DefaultASRPrefer(); got != want {
		t.Fatalf("EffectiveASRPrefer = %q, want platform default %q", got, want)
	}

	// Updating top-level endpoint on a fresh config must change resolved remote routing
	const customEp = "https://custom.example/v1/audio/transcriptions"
	if err := UpdateKey(path, "endpoint", customEp); err != nil {
		t.Fatalf("UpdateKey(endpoint) on default config failed: %v", err)
	}
	cfg2, err := Load(path)
	if err != nil {
		t.Fatalf("Load after endpoint edit: %v", err)
	}
	if ep, _, _ := cfg2.ResolvedRemoteASR(); ep != customEp {
		t.Fatalf("ResolvedRemoteASR endpoint = %q, want %q", ep, customEp)
	}
}

func TestLoadValidatesEnvWhenConfigFileMissing(t *testing.T) {
	clearCantripEnv(t)
	t.Setenv("CANTRIP_ASR_MODE", "not-a-mode")
	missing := filepath.Join(t.TempDir(), "does-not-exist.toml")
	if _, err := Load(missing); err == nil {
		t.Fatal("expected Load to fail validation on invalid CANTRIP_ASR_MODE even when file is absent")
	}
}

func TestLegacyEnvAndShadowedUpdateKey(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	raw := `
hotkey = "CTRL + SPACE"
endpoint = "https://legacy.example/v1/audio/transcriptions"
model = "legacy-model"

[asr]
mode = "auto"
remote_endpoint = "https://explicit.example/v1/audio/transcriptions"
remote_model = "explicit-model"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	// UpdateKey must refuse legacy keys when explicitly shadowed by [asr].remote_*
	if err := UpdateKey(path, "endpoint", "https://new.example/v1/audio/transcriptions"); err == nil {
		t.Fatal("expected UpdateKey(endpoint) to be refused when asr.remote_endpoint is set")
	}
	if err := UpdateKey(path, "model", "other-model"); err == nil {
		t.Fatal("expected UpdateKey(model) to be refused when asr.remote_model is set")
	}

	// Legacy env vars override remote routing even when [asr].remote_* is set
	t.Setenv("CANTRIP_ENDPOINT", "https://env-legacy.example/v1/audio/transcriptions")
	t.Setenv("CANTRIP_MODEL", "env-legacy-model")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load with legacy env: %v", err)
	}
	ep, model, _ := cfg.ResolvedRemoteASR()
	if ep != "https://env-legacy.example/v1/audio/transcriptions" || model != "env-legacy-model" {
		t.Fatalf("legacy env did not route: ep=%q model=%q", ep, model)
	}

	// New CANTRIP_REMOTE_* takes higher precedence than CANTRIP_ENDPOINT/MODEL
	t.Setenv("CANTRIP_REMOTE_ENDPOINT", "https://env-new.example/v1/audio/transcriptions")
	t.Setenv("CANTRIP_REMOTE_MODEL", "env-new-model")
	cfg2, err := Load(path)
	if err != nil {
		t.Fatalf("Load with new env: %v", err)
	}
	ep2, model2, _ := cfg2.ResolvedRemoteASR()
	if ep2 != "https://env-new.example/v1/audio/transcriptions" || model2 != "env-new-model" {
		t.Fatalf("new env did not take precedence: ep=%q model=%q", ep2, model2)
	}
}

func TestGlowStylesFromConfigAndEnv(t *testing.T) {
	clearCantripEnv(t)
	styles := []string{
		"horizon", "orbit", "prism", "opal", "notch", "scope", "lissajous", "orb",
		"spectra", "sparks", "northern", "tide", "halftone", "tesla", "tally", "viewfinder", "console",
	}
	for _, style := range styles {
		t.Run(style, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := EnsureFile(path); err != nil {
				t.Fatal(err)
			}
			if err := UpdateKey(path, "glow_style", style); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil || cfg.GlowStyle != style {
				t.Errorf("glow_style from config = %q, want %q (err=%v)", cfg.GlowStyle, style, err)
			}

			other := "scope"
			if style == other {
				other = "horizon"
			}
			if err := UpdateKey(path, "glow_style", other); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CANTRIP_GLOW_STYLE", style)
			cfg, err = Load(path)
			if err != nil || cfg.GlowStyle != style {
				t.Errorf("glow_style from environment = %q, want %q (err=%v)", cfg.GlowStyle, style, err)
			}
		})
	}
}

func TestCustomGlowStyleValidationIsSyntaxOnly(t *testing.T) {
	clearCantripEnv(t)
	dir := t.TempDir()
	t.Setenv("CANTRIP_THEMES_DIR", filepath.Join(dir, "not-created"))
	path := filepath.Join(dir, "config.toml")
	if err := UpdateKey(path, "glow_style", "custom/does-not-exist"); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(path); err != nil || cfg.GlowStyle != "custom/does-not-exist" {
		t.Fatalf("load missing custom style: style=%q err=%v", cfg.GlowStyle, err)
	}
	for _, id := range []string{"custom/", "custom/../scope", "custom/Uppercase", "unknown"} {
		if err := UpdateKey(path, "glow_style", id); err == nil {
			t.Errorf("accepted invalid configured style %q", id)
		}
	}
	t.Setenv("CANTRIP_GLOW_STYLE", "custom/env-only")
	if cfg, err := Load(path); err != nil || cfg.GlowStyle != "custom/env-only" {
		t.Fatalf("missing custom environment selection: style=%q err=%v", cfg.GlowStyle, err)
	}
}

func TestLoadFallsBackFromRemovedGlowStyles(t *testing.T) {
	clearCantripEnv(t)
	for _, style := range []string{"aurora", "ember"} {
		t.Run(style, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(path, []byte("glow_style = \""+style+"\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil || cfg.GlowStyle != "horizon" {
				t.Errorf("legacy glow_style from config = %q, want horizon (err=%v)", cfg.GlowStyle, err)
			}

			t.Setenv("CANTRIP_GLOW_STYLE", style)
			cfg, err = Load(filepath.Join(dir, "missing.toml"))
			if err != nil || cfg.GlowStyle != "horizon" {
				t.Errorf("legacy glow_style from environment = %q, want horizon (err=%v)", cfg.GlowStyle, err)
			}
		})
	}
}
