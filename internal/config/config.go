package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

var (
	GlowTargets = []string{"window", "monitor"}
	GlowStyles  = []string{
		"horizon", "orbit", "prism", "opal",
		"notch", "scope", "lissajous", "orb",
		"spectra", "sparks", "northern", "tide",
		"halftone", "tesla", "tally", "viewfinder",
		"console",
	}
	PasteModes = []string{"clipboard", "wtype"}
	LLMFormats = []string{"auto", "messages", "completions", "responses"}
	ASRModes   = []string{"auto", "local", "remote"}
	ASRPrefers = []string{"local", "remote"}
)

const DefaultConfigTemplate = `# cantrip — cross-platform voice-to-text (Linux/Hyprland + macOS)
# Single hotkey toggle: press once to talk, press again to paste.
# First-run setup writes a local-only config if you don't have one yet, and
# needs internet once to download the speech model. Saved edits apply within
# a few seconds; an edit that doesn't load is reported and changes nothing.

hotkey = "CTRL + SPACE"
language = "en"

# Glow hugs the focused window ("window") or full monitor ("monitor")
glow_target = "window"
# Visualization flavor:
# "horizon" | "orbit" | "prism" | "opal" | "notch" | "scope" | "lissajous" | "orb"
# "spectra" | "sparks" | "northern" | "tide" | "halftone" | "tesla" | "tally" | "viewfinder" | "console"
# "none" turns the glow off.
# For custom/<slug>, run: cantrip config set glow_style custom/<slug>
# This checks compilation before saving, not GPU rendering. See cantrip theme --help.
glow_style = "horizon"

paste_mode = "clipboard" # "clipboard" | "wtype"
sounds = true

# Optional vocabulary hints (used by Whisper models and LLM post-processing)
# vocabulary = ["Kubernetes", "PostgreSQL"]

[asr]
# "auto" tries the preferred backend first and can fail over to the other backend
# (sending audio there if the primary fails). Use mode = "local" to disable remote ASR.
mode = "auto"
# In "auto" mode, defaults to "local" on macOS and "remote" on Linux when omitted:
# prefer = "local"
# Maximum audio per recognition request, in whole seconds (10–300).
# chunk_seconds = 60
local_endpoint = "http://127.0.0.1:8786/v1/audio/transcriptions"
local_model = "istupakov/parakeet-tdt-0.6b-v3-onnx"
# Linux has no built-in transcriber. Run the local server (make install-local-asr) or set
# remote_endpoint and remote_model below; until one of them is in place, dictation fails.
# A remote OpenAI-compatible endpoint, for example a self-hosted Speaches server or:
# remote_endpoint = "https://api.openai.com/v1/audio/transcriptions"
# remote_model = "whisper-1"
# remote_api_key_env = "OPENAI_API_KEY"
# remote_api_key = ""

[postprocess]
# Optional text cleanup is separate from recognition. Enabling this with a remote
# endpoint sends recognized text there even when recognition is local.
enabled = false
# "auto" detects from URL path ("/messages", "/responses", or "/completions")
format = "auto"
endpoint = "https://openrouter.ai/api/v1/responses"
# Existing models lists use only the first nonblank entry, ahead of model.
# To switch to model, remove or empty models. bench_interval_min and hedge_ms are ignored.
model = "thinkingmachines/inkling-2-mini"
# Benchmarks and automatic backup models were removed. One cleanup call uses the
# original recognition text on failure; an offline service may take timeout_sec to fail.
# Later dictations then skip cleanup until a background check finds it working again.
# Prefer api_key_env to keep secrets out of config.toml (or set api_key directly; file is chmod 0600).
# Cantrip.app reads the variable from your login shell, so an export in your shell profile is enough.
api_key_env = "OPENROUTER_API_KEY"
api_key = ""
timeout_sec = 8
# Output ceiling. Requests grow with transcript length, up to this cap.
# Existing positive limits still apply. Edit an older max_tokens = 512 here to raise
# it to 4096, or omit it for the default. More output can cost more. Even when the
# service reports a complete result, a model can still omit or invent words.
# If raising max_tokens for long dictations, consider raising timeout_sec too; on timeout, Cantrip uses the raw transcript.
max_tokens = 4096
prompt = """Clean up the dictated speech for punctuation, capitalization, and obvious transcription glitches. Preserve the speaker's exact wording, tone, and meaning. Return only the cleaned text with no preamble or quotes."""
`

const DefaultPostProcessMaxTokens = 4096

type PostProcessConfig struct {
	Enabled         bool     `toml:"enabled"`
	Format          string   `toml:"format"`
	Endpoint        string   `toml:"endpoint"`
	Model           string   `toml:"model"`
	Models          []string `toml:"models"`
	APIKeyEnv       string   `toml:"api_key_env"`
	APIKey          string   `toml:"api_key"`
	TimeoutSec      int      `toml:"timeout_sec"`
	MaxTokens       int      `toml:"max_tokens"`
	Prompt          string   `toml:"prompt"`
	ProviderSort    string   `toml:"provider_sort"`    // OpenRouter: "latency" | "throughput" | "price"
	Providers       []string `toml:"providers"`        // Optional OpenRouter provider preference order (e.g. ["Cerebras", "Groq"])
	ReasoningEffort string   `toml:"reasoning_effort"` // e.g. "none" (default on OpenRouter) | "minimal" | "low" | "default"
}

// ResolvedModel keeps the legacy models list ahead of the single model setting.
func (p PostProcessConfig) ResolvedModel() string {
	for _, model := range p.Models {
		if m := strings.TrimSpace(model); m != "" {
			return m
		}
	}
	return strings.TrimSpace(p.Model)
}

// ResolveAPIKey returns the configured key (inline or from env) without ever logging it.
func (p PostProcessConfig) ResolveAPIKey() string {
	return resolveKey(p.APIKey, p.APIKeyEnv)
}

type ASRConfig struct {
	Mode            string `toml:"mode"`   // "auto" | "local" | "remote"
	Prefer          string `toml:"prefer"` // "local" | "remote"
	ChunkSeconds    int    `toml:"chunk_seconds"`
	LocalEndpoint   string `toml:"local_endpoint"`     // local OpenAI-compatible STT endpoint
	LocalModel      string `toml:"local_model"`        // local model identifier
	RemoteEndpoint  string `toml:"remote_endpoint"`    // remote OpenAI-compatible STT endpoint
	RemoteModel     string `toml:"remote_model"`       // remote model identifier
	RemoteAPIKey    string `toml:"remote_api_key"`     // optional inline API key
	RemoteAPIKeyEnv string `toml:"remote_api_key_env"` // optional env var name for API key
}

type Config struct {
	Hotkey         string            `toml:"hotkey"`
	Endpoint       string            `toml:"endpoint"`
	APIKey         string            `toml:"api_key"`
	APIKeyEnv      string            `toml:"api_key_env"`
	Model          string            `toml:"model"`
	Language       string            `toml:"language"`
	GlowTarget     string            `toml:"glow_target"`
	GlowStyle      string            `toml:"glow_style"`
	PasteMode      string            `toml:"paste_mode"`
	Sounds         bool              `toml:"sounds"`
	Vocabulary     []string          `toml:"vocabulary"`
	SampleRate     int               `toml:"sample_rate"`
	MinSeconds     float64           `toml:"min_seconds"`
	NoiseFloor     float64           `toml:"noise_floor"`
	HTTPTimeoutSec int               `toml:"http_timeout_sec"`
	ASR            ASRConfig         `toml:"asr"`
	PostProcess    PostProcessConfig `toml:"postprocess"`

	remoteKeyCleared bool
}

func (c Config) EffectiveASRMode() string {
	if m := strings.TrimSpace(c.ASR.Mode); m != "" {
		return m
	}
	return "auto"
}

func (c Config) EffectiveASRPrefer() string {
	if p := strings.TrimSpace(c.ASR.Prefer); p != "" {
		return p
	}
	return platform.DefaultASRPrefer()
}

func (c Config) ResolvedLocalASR() (endpoint, model string) {
	endpoint = strings.TrimSpace(c.ASR.LocalEndpoint)
	if endpoint == "" {
		endpoint = platform.DefaultLocalASREndpoint
	}
	model = strings.TrimSpace(c.ASR.LocalModel)
	if model == "" {
		model = "istupakov/parakeet-tdt-0.6b-v3-onnx"
	}
	return endpoint, model
}

func (c Config) ResolvedRemoteASR() (endpoint, model, apiKey string) {
	explicitRemote := strings.TrimSpace(c.ASR.RemoteEndpoint)
	legacyEndpoint := strings.TrimSpace(c.Endpoint)
	usedLegacyEndpoint := explicitRemote == "" || explicitRemote == legacyEndpoint

	if explicitRemote != "" {
		endpoint = explicitRemote
	} else {
		endpoint = legacyEndpoint
	}
	model = strings.TrimSpace(c.ASR.RemoteModel)
	if model == "" {
		model = strings.TrimSpace(c.Model)
	}
	if c.remoteKeyCleared {
		return endpoint, model, ""
	}
	if k := strings.TrimSpace(c.ASR.RemoteAPIKey); k != "" {
		apiKey = k
	} else if env := strings.TrimSpace(c.ASR.RemoteAPIKeyEnv); env != "" {
		apiKey = strings.TrimSpace(os.Getenv(env))
	} else if usedLegacyEndpoint {
		// Only inherit legacy api_key / api_key_env when the endpoint came from the legacy field.
		apiKey = c.ResolveASRKey()
	}
	return endpoint, model, apiKey
}

// IsSecretKey reports whether a config key holds sensitive credentials that must not be echoed.
func IsSecretKey(key string) bool {
	switch strings.TrimSpace(key) {
	case "api_key", "asr.remote_api_key", "postprocess.api_key":
		return true
	default:
		return false
	}
}

func (c Config) ResolveASRKey() string {
	return resolveKey(c.APIKey, c.APIKeyEnv)
}

func resolveKey(inline, env string) string {
	if k := strings.TrimSpace(inline); k != "" {
		return k
	}
	if name := strings.TrimSpace(env); name != "" {
		return strings.TrimSpace(os.Getenv(name))
	}
	return ""
}

func Default() Config {
	return Config{
		Hotkey:         platform.DefaultHotkey(),
		Model:          "istupakov/parakeet-tdt-0.6b-v3-onnx",
		Language:       "en",
		GlowTarget:     "window",
		GlowStyle:      "horizon",
		PasteMode:      "clipboard",
		Sounds:         true,
		SampleRate:     16000,
		MinSeconds:     0.25,
		NoiseFloor:     0.012,
		HTTPTimeoutSec: 20,
		ASR: ASRConfig{
			Mode:          "auto",
			Prefer:        platform.DefaultASRPrefer(),
			ChunkSeconds:  60,
			LocalEndpoint: platform.DefaultLocalASREndpoint,
			LocalModel:    "istupakov/parakeet-tdt-0.6b-v3-onnx",
		},
		PostProcess: PostProcessConfig{
			Enabled:    false,
			Format:     "auto",
			Endpoint:   "https://openrouter.ai/api/v1/responses",
			Model:      "thinkingmachines/inkling-2-mini",
			APIKeyEnv:  "OPENROUTER_API_KEY",
			TimeoutSec: 8,
			MaxTokens:  DefaultPostProcessMaxTokens,
			Prompt:     "Clean up the dictated speech for punctuation, capitalization, and obvious transcription glitches. Preserve the speaker's exact wording, tone, and meaning. Return only the cleaned text with no preamble or quotes.",
		},
	}
}

func RuntimeDir() string {
	return platform.RuntimeDir()
}

func DaemonSockPath() string {
	if p := os.Getenv("CANTRIP_SOCK"); p != "" {
		return p
	}
	return filepath.Join(RuntimeDir(), "cantrip.sock")
}

func OverlaySockPath() string {
	if p := os.Getenv("CANTRIP_OVERLAY_SOCK"); p != "" {
		return p
	}
	return filepath.Join(RuntimeDir(), "cantrip-overlay.sock")
}

func StateFilePath() string {
	if p := os.Getenv("CANTRIP_STATE_FILE"); p != "" {
		return p
	}
	return filepath.Join(RuntimeDir(), "cantrip-state.json")
}

func DefaultConfigPath() string {
	if p := os.Getenv("CANTRIP_CONFIG"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "cantrip", "config.toml")
}

// NoGlow turns the glow off. It is a glow_style value, not a shader in GlowStyles.
const NoGlow = "none"

func validGlowStyle(id string) bool {
	_, custom := themes.CustomSlug(id)
	return custom || id == NoGlow || slices.Contains(GlowStyles, id)
}

// ThemeStore resolves source and cache roots in the current process environment.
func ThemeStore() themes.Store { return themes.Store{Sources: ThemesDir(), Cache: ThemesCacheDir()} }

// ThemesDir resolves the editable root without validating or creating it.
func ThemesDir() string {
	if path := os.Getenv("CANTRIP_THEMES_DIR"); path != "" {
		absolute, _ := filepath.Abs(path)
		return absolute
	}
	return themeDir("XDG_CONFIG_HOME", ".config")
}

// ThemesCacheDir resolves the separate, derived-artifact root.
func ThemesCacheDir() string {
	return themeDir("XDG_CACHE_HOME", ".cache")
}

func themeDir(variable, fallback string) string {
	base := os.Getenv(variable)
	if !filepath.IsAbs(base) {
		home, _ := os.UserHomeDir()
		if !filepath.IsAbs(home) {
			return ""
		}
		base = filepath.Join(home, fallback)
	}
	return filepath.Join(base, "cantrip", "themes")
}

func DefaultHyprLuaPath() string {
	if p := os.Getenv("CANTRIP_HYPR_LUA"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "cantrip", "hypr.lua")
}

func StateDir() string {
	if stateDir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(stateDir) {
		return filepath.Join(stateDir, "cantrip")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "cantrip")
}

// DefaultRecordingsDir keeps the legacy failed directory so pending WAVs stay eligible for retry.
func DefaultRecordingsDir() string { return filepath.Join(StateDir(), "failed") }

// resolveConfigTarget resolves symlinks even when the final target file does not yet exist
// (dangling symlink), so first-run initialization and atomic rewrites populate the target
// without replacing the symlink itself.
func resolveConfigTarget(path string) (string, error) {
	cur := path
	followed := false
	for hops := 0; hops < 16; hops++ {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return resolved, nil
		}
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// Target does not exist yet: split basename off without lexical Join/Clean
				// so `..` after any preceding symlink component is resolved by EvalSymlinks.
				dirPart, base := filepath.Split(cur)
				if dirPart == "" {
					dirPart = "."
				}
				if resolvedDir, dirErr := filepath.EvalSymlinks(dirPart); dirErr == nil {
					return filepath.Join(resolvedDir, base), nil
				} else if followed {
					return "", fmt.Errorf("config symlink %s points into missing directory %s: %w", path, dirPart, dirErr)
				}
				return cur, nil
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return cur, nil
		}
		link, err := os.Readlink(cur)
		if err != nil {
			return "", fmt.Errorf("read config symlink %s: %w", cur, err)
		}
		followed = true
		if filepath.IsAbs(link) {
			cur = link
		} else {
			baseDir, _ := filepath.Split(cur)
			if baseDir == "" {
				baseDir = "."
			}
			if resolvedDir, dirErr := filepath.EvalSymlinks(baseDir); dirErr == nil {
				baseDir = resolvedDir
			}
			sep := string(filepath.Separator)
			if strings.HasSuffix(baseDir, sep) {
				cur = baseDir + link
			} else {
				cur = baseDir + sep + link
			}
		}
	}
	return "", fmt.Errorf("too many symlink hops resolving %s", path)
}

// EnsureFile creates path (or the target of a dangling symlink) with DefaultConfigTemplate
// if it does not yet exist. Uses atomic temp + hard link so concurrent callers can never
// truncate an existing file or leave a half-written config behind.
func EnsureFile(path string) error {
	return ensureFile(path, DefaultConfigTemplate, nil)
}

// EnsureLocalFile is for first setup, not ordinary config creation or migration.
func EnsureLocalFile(path string) error {
	template := strings.Replace(DefaultConfigTemplate, `mode = "auto"`, `mode = "local"`, 1)
	return ensureFile(path, template, func() error {
		defaults := Default()
		for key, want := range map[string]string{
			"CANTRIP_ASR_MODE":       "local",
			"CANTRIP_LOCAL_ENDPOINT": defaults.ASR.LocalEndpoint,
			"CANTRIP_LOCAL_MODEL":    defaults.ASR.LocalModel,
		} {
			if value := os.Getenv(key); value != "" && value != want {
				return fmt.Errorf("%s overrides the bundled local route; remove that override before first setup", key)
			}
		}
		return nil
	})
}

func ensureFile(path, template string, beforeCreate func() error) error {
	target, err := resolveConfigTarget(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	if beforeCreate != nil {
		if err := beforeCreate(); err != nil {
			return err
		}
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-init-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(template); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmpName, target); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		return fmt.Errorf("initialize config %s: %w", target, err)
	}
	return nil
}

// Load uses defaults when the file is absent and returns the decoded configuration
// on validation errors. It returns no partial configuration on read or decode errors.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err == nil {
		if _, err := toml.Decode(string(data), &cfg); err != nil {
			return Config{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}
	applyEnv(&cfg)
	return cfg, cfg.Validate()
}

func applyEnv(cfg *Config) {
	effectiveRemote := func(c *Config) string {
		if ep := strings.TrimSpace(c.ASR.RemoteEndpoint); ep != "" {
			return ep
		}
		return strings.TrimSpace(c.Endpoint)
	}
	origRemote := effectiveRemote(cfg)
	hadNestedKey := strings.TrimSpace(cfg.ASR.RemoteAPIKey) != "" || strings.TrimSpace(cfg.ASR.RemoteAPIKeyEnv) != ""

	if v := os.Getenv("CANTRIP_HOTKEY"); v != "" {
		cfg.Hotkey = v
	}
	if v := os.Getenv("CANTRIP_ENDPOINT"); v != "" {
		cfg.Endpoint = v
		cfg.ASR.RemoteEndpoint = v
	}
	if v := os.Getenv("CANTRIP_MODEL"); v != "" {
		cfg.Model = v
		cfg.ASR.RemoteModel = v
	}
	if v := os.Getenv("CANTRIP_LANGUAGE"); v != "" {
		cfg.Language = v
	}
	if v := os.Getenv("CANTRIP_GLOW_TARGET"); v != "" {
		cfg.GlowTarget = v
	}
	if v := os.Getenv("CANTRIP_GLOW_STYLE"); v != "" {
		cfg.GlowStyle = v
	}
	switch cfg.GlowStyle {
	case "aurora", "ember":
		// Removed styles. They were variations on horizon, and an old config must still load.
		cfg.GlowStyle = "horizon"
	}
	if v := os.Getenv("CANTRIP_PASTE_MODE"); v != "" {
		cfg.PasteMode = v
	}
	if v := os.Getenv("CANTRIP_ASR_MODE"); v != "" {
		cfg.ASR.Mode = v
	}
	if v := os.Getenv("CANTRIP_ASR_PREFER"); v != "" {
		cfg.ASR.Prefer = v
	}
	if v := os.Getenv("CANTRIP_LOCAL_ENDPOINT"); v != "" {
		cfg.ASR.LocalEndpoint = v
	}
	if v := os.Getenv("CANTRIP_LOCAL_MODEL"); v != "" {
		cfg.ASR.LocalModel = v
	}
	if v := os.Getenv("CANTRIP_REMOTE_ENDPOINT"); v != "" {
		cfg.ASR.RemoteEndpoint = v
	}
	if v := os.Getenv("CANTRIP_REMOTE_MODEL"); v != "" {
		cfg.ASR.RemoteModel = v
	}

	// Clear the file's nested credentials if the FINAL effective remote endpoint differs
	// from the file's effective remote endpoint (explicit [asr].remote_endpoint or top-level
	// endpoint) and a nested credential was configured; block fallback to any legacy key.
	if effectiveRemote(cfg) != origRemote && hadNestedKey {
		cfg.ASR.RemoteAPIKey = ""
		cfg.ASR.RemoteAPIKeyEnv = ""
		cfg.remoteKeyCleared = true
	}
}

func (c Config) Validate() error {
	if !slices.Contains(GlowTargets, c.GlowTarget) {
		return fmt.Errorf("glow_target must be one of %v, got %q", GlowTargets, c.GlowTarget)
	}
	if !validGlowStyle(c.GlowStyle) {
		return fmt.Errorf("glow_style must be one of %v, none or custom/<slug>, got %q", GlowStyles, c.GlowStyle)
	}
	if !slices.Contains(PasteModes, c.PasteMode) {
		return fmt.Errorf("paste_mode must be one of %v, got %q", PasteModes, c.PasteMode)
	}
	if c.ASR.Mode != "" && !slices.Contains(ASRModes, c.ASR.Mode) {
		return fmt.Errorf("asr.mode must be one of %v, got %q", ASRModes, c.ASR.Mode)
	}
	if c.ASR.Prefer != "" && !slices.Contains(ASRPrefers, c.ASR.Prefer) {
		return fmt.Errorf("asr.prefer must be one of %v, got %q", ASRPrefers, c.ASR.Prefer)
	}
	if err := validateASRChunkSeconds(c.ASR.ChunkSeconds); err != nil {
		return err
	}
	if c.PostProcess.Format != "" && !slices.Contains(LLMFormats, c.PostProcess.Format) {
		return fmt.Errorf("postprocess.format must be one of %v, got %q", LLMFormats, c.PostProcess.Format)
	}
	return nil
}

func validateASRChunkSeconds(seconds int) error {
	if seconds < 10 || seconds > 300 {
		return errors.New("asr.chunk_seconds must be between 10 and 300 seconds")
	}
	return nil
}

// UpdateKey updates a single top-level, asr.<key>, or postprocess.<key> setting in config.toml
// while preserving comments, formatting, symlink targets, and Linux/macOS concurrent write safety.
func UpdateKey(path, key, value string) error {
	var section, field string
	switch {
	case strings.HasPrefix(key, "postprocess."):
		section = "postprocess"
		field = strings.TrimPrefix(key, "postprocess.")
	case strings.HasPrefix(key, "asr."):
		section = "asr"
		field = strings.TrimPrefix(key, "asr.")
	default:
		field = key
	}

	rendered, err := formatValue(section, field, value)
	if err != nil {
		return err
	}

	targetPath, err := resolveConfigTarget(path)
	if err != nil {
		return err
	}
	unlock, err := lockConfigFile(targetPath)
	if err != nil {
		return err
	}
	defer unlock()

	if err := EnsureFile(targetPath); err != nil {
		return err
	}
	raw, err := os.ReadFile(targetPath)
	if err != nil {
		return err
	}
	// Refuse legacy top-level endpoint/model updates when explicitly shadowed by [asr].remote_*
	if section == "" && (field == "endpoint" || field == "model") {
		var existing Config
		if _, decErr := toml.Decode(string(raw), &existing); decErr == nil {
			if field == "endpoint" && strings.TrimSpace(existing.ASR.RemoteEndpoint) != "" {
				return errors.New("endpoint is shadowed by asr.remote_endpoint; set asr.remote_endpoint instead")
			}
			if field == "model" && strings.TrimSpace(existing.ASR.RemoteModel) != "" {
				return errors.New("model is shadowed by asr.remote_model; set asr.remote_model instead")
			}
		}
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	curSection := ""
	replaced := false
	insertIdx := -1

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && !strings.HasPrefix(trimmed, "[[") {
			curSection = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if curSection == section {
				insertIdx = i + 1
			}
			continue
		}
		if curSection == section {
			if strings.HasPrefix(trimmed, field+" ") || strings.HasPrefix(trimmed, field+"=") {
				lines[i] = field + " = " + rendered
				replaced = true
				break
			}
		}
	}

	if !replaced {
		entry := field + " = " + rendered
		if section == "" {
			// Insert before the first [section] header if one exists
			firstSec := len(lines)
			for i, line := range lines {
				if strings.HasPrefix(strings.TrimSpace(line), "[") {
					firstSec = i
					break
				}
			}
			lines = slices.Insert(lines, firstSec, entry)
		} else if insertIdx >= 0 {
			lines = slices.Insert(lines, insertIdx, entry)
		} else {
			lines = append(lines, "", "["+section+"]", entry)
		}
	}

	out := strings.Join(lines, "\n") + "\n"
	// Validate before writing so UpdateKey can never corrupt config.toml
	var check Config
	if _, err := toml.Decode(out, &check); err != nil {
		return fmt.Errorf("refusing to write invalid TOML: %w", err)
	}
	if err := writeFileSecure(targetPath, []byte(out)); err != nil {
		return err
	}
	if section == "" && field == "glow_style" {
		previous := Default()
		_, _ = toml.Decode(string(raw), &previous)
		applyEnv(&previous) // The list shows the effective style.
		rememberTheme(targetPath, previous.GlowStyle, value)
	}
	return nil
}

// writeFileSecure atomically writes data with 0600 permissions, tightening any existing permissive mode.
func writeFileSecure(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func formatValue(section, field, value string) (string, error) {
	if section == "" {
		switch field {
		case "hotkey", "endpoint", "model", "language":
			b, _ := json.Marshal(value)
			return string(b), nil
		case "glow_target":
			if !slices.Contains(GlowTargets, value) {
				return "", fmt.Errorf("glow_target must be one of %v", GlowTargets)
			}
			b, _ := json.Marshal(value)
			return string(b), nil
		case "glow_style":
			if !validGlowStyle(value) {
				return "", fmt.Errorf("glow_style must be one of %v, none or custom/<slug>", GlowStyles)
			}
			b, _ := json.Marshal(value)
			return string(b), nil
		case "paste_mode":
			if !slices.Contains(PasteModes, value) {
				return "", fmt.Errorf("paste_mode must be one of %v", PasteModes)
			}
			b, _ := json.Marshal(value)
			return string(b), nil
		case "sounds":
			low := strings.ToLower(strings.TrimSpace(value))
			if low != "true" && low != "false" {
				return "", errors.New("sounds must be 'true' or 'false'")
			}
			return low, nil
		default:
			return "", fmt.Errorf("unsupported config key %q", field)
		}
	}
	if section == "asr" {
		switch field {
		case "mode":
			if !slices.Contains(ASRModes, value) {
				return "", fmt.Errorf("asr.mode must be one of %v", ASRModes)
			}
			b, _ := json.Marshal(value)
			return string(b), nil
		case "prefer":
			if !slices.Contains(ASRPrefers, value) {
				return "", fmt.Errorf("asr.prefer must be one of %v", ASRPrefers)
			}
			b, _ := json.Marshal(value)
			return string(b), nil
		case "chunk_seconds":
			seconds, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				return "", errors.New("asr.chunk_seconds must be a whole number of seconds")
			}
			if err := validateASRChunkSeconds(seconds); err != nil {
				return "", err
			}
			return strconv.Itoa(seconds), nil
		case "local_endpoint", "local_model", "remote_endpoint", "remote_model", "remote_api_key", "remote_api_key_env":
			b, _ := json.Marshal(value)
			return string(b), nil
		default:
			return "", fmt.Errorf("unsupported config key %q", "asr."+field)
		}
	}
	if section == "postprocess" {
		switch field {
		case "enabled":
			low := strings.ToLower(strings.TrimSpace(value))
			if low != "true" && low != "false" {
				return "", errors.New("postprocess.enabled must be 'true' or 'false'")
			}
			return low, nil
		case "format":
			if !slices.Contains(LLMFormats, value) {
				return "", fmt.Errorf("postprocess.format must be one of %v", LLMFormats)
			}
			b, _ := json.Marshal(value)
			return string(b), nil
		case "endpoint", "model", "api_key_env", "api_key", "prompt":
			b, _ := json.Marshal(value)
			return string(b), nil
		case "models":
			list := []string{}
			for _, part := range strings.Split(value, ",") {
				if p := strings.TrimSpace(part); p != "" {
					list = append(list, p)
				}
			}
			b, _ := json.Marshal(list)
			return string(b), nil
		default:
			return "", fmt.Errorf("unsupported config key %q", "postprocess."+field)
		}
	}
	return "", fmt.Errorf("unsupported config section %q", section)
}

// ResolveEditorCommand safely splits multi-token $EDITOR values like "omarchy-launch-editor --inline".
func ResolveEditorCommand(editorEnv, filePath string) []string {
	parts := splitShellWords(strings.TrimSpace(editorEnv))
	if len(parts) == 0 {
		parts = []string{"nvim"}
	}
	return append(parts, filePath)
}

func splitShellWords(s string) []string {
	var out []string
	var cur strings.Builder
	inSingle, inDouble, escaped := false, false, false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && !inSingle:
			escaped = true
		case r == '\'' && !inDouble:
			inSingle = !inSingle
		case r == '"' && !inSingle:
			inDouble = !inDouble
		case (r == ' ' || r == '\t') && !inSingle && !inDouble:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
