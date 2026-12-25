package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/daemon"
	"github.com/idle-hands-llc/cantrip/internal/install"
	"github.com/idle-hands-llc/cantrip/internal/overlay"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/setup"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

// version is the release tag without its v. Release builds set it with -ldflags.
var version string

// buildVersion falls back to the version Go records from Git in a source build.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "unknown"
}

func main() {
	if len(os.Args) < 2 {
		st, err := setupStore().Start()
		if err == nil && (!st.CanRun || st.Kind == setup.Current && (st.NextStep != "" || st.ActivationPending)) {
			err = runSetupCommand("first-run", nil)
		} else if err == nil {
			notifySetup(st)
			usage()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "cantrip:", err)
			os.Exit(1)
		}
		return
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "serve":
		runServe(refreshThemeAuthorKit)
	case "paths":
		runPaths(args)
	case "toggle", "start", "stop", "cancel", "retry", "copy", "reload":
		if (cmd == "retry" || cmd == "copy") && len(args) > 0 {
			if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
				usage()
				return
			}
			fmt.Fprintf(os.Stderr, "Usage: cantrip %s [-h|--help]\n", cmd)
			os.Exit(2)
		}
		runDaemonCommand(cmd)
	case "status":
		runStatus(args)
	case "config":
		runConfig(args)
	case "theme":
		if err := runTheme(args); err != nil {
			fmt.Fprintln(os.Stderr, "cantrip:", err)
			os.Exit(1)
		}
	case "preview":
		runPreview(args)
	case "demo":
		runDemo(args)
	case "setup", "restart":
		if err := runSetupCommand(cmd, args); err != nil {
			fmt.Fprintln(os.Stderr, "cantrip:", err)
			os.Exit(1)
		}
	case "version", "--version":
		fmt.Println("cantrip", buildVersion())
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		usage()
		os.Exit(1)
	}
}

func runServe(refreshAuthorKit func(themes.Store)) {
	st, err := setupStore().Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cantrip:", err)
		return
	}
	notifySetup(st)
	if !st.CanRun {
		return // Do not trigger a systemd Restart=on-failure loop.
	}
	paths, err := resolveRuntimePaths()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cantrip:", err)
		os.Exit(1)
	}
	d := daemon.New(
		config.DefaultConfigPath(),
		config.DefaultHyprLuaPath(),
		paths.BindingCLI(),
		paths.StateFile,
		paths.DaemonSock,
		overlay.NewClient(paths.OverlaySock),
	)
	// Kit filesystem calls may stall. Neither readiness nor shutdown waits for them.
	go func() { refreshAuthorKit(config.ThemeStore()) }()
	if err := d.ServeForever(); err != nil {
		fmt.Fprintf(os.Stderr, "cantrip: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`cantrip — cross-platform voice-to-text (Linux/Hyprland + macOS)

Usage: cantrip <command> [flags]

  toggle          Start or stop dictation
  cancel          Abort current recording
  retry           Retry the newest unresolved recording using today's settings; copy, don't paste
  copy            Copy the last successful text in full, without pasting
  status          Show status and check local/remote ASR health (--json, --no-health)
  paths           Print runtime, config and installed asset paths (--json)
  config [cmd]    Edit config.toml (or: config show | path | set <key> <value> | init-local)
  theme [cmd]     Discover, author, check and preview custom themes (theme --help)
  demo [flags]    Live mic-reactive soundwave test (--seconds 6 --target window|monitor --style horizon)
  preview [cmd]   Control the persistent live glow preview (start | stop | toggle)
  setup           Start or resume setup (--status --json, --remove)
  restart         Restart Cantrip while idle
  serve           Run the background dictation daemon
  version         Print the installed version (or: --version)

Recognition and cleanup:
  Text cleanup is off by default. When enabled, it can send recognized text
  to a remote service even with local recognition. Cleanup uses only one model;
  there is no automatic backup.

Recovery:
  Cantrip keeps audio from the last five completed dictations that reached
  recognition, including errors, blanks, and successes even if paste fails.
  The oldest audio is evicted first, regardless of outcome, with no time-based
  expiry. Find the owner-only files in $XDG_STATE_HOME/cantrip/failed
  (default: ~/.local/state/cantrip/failed).

  Retry uses only the newest unresolved .wav. It can send previously local
  audio to a remote recognizer or text to an enabled cleanup service. A blank
  retry leaves that file pending and can block older recordings. Successful
  dictations and retries that copy successfully have the suffix .wav.saved.
  While idle, open these files in a WAV player, move or delete them, or remove
  only .saved from a filename to make it eligible for retry again. If your
  player needs a .wav extension, use a copy outside the recordings folder.
  Before a downgrade to failure-only software, manually delete .wav.saved
  files: the older software neither retries nor prunes them.

  Copy successful text before the next successful dictation or a daemon restart.
`)
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func runDaemonCommand(rpc string) {
	sock := config.DaemonSockPath()
	res, err := daemon.SendCommand(sock, rpc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cantrip daemon is not running (%s): %v\n", sock, err)
		os.Exit(1)
	}
	printJSON(res)
	if !res.OK {
		printDaemonFailureStderr(res)
		os.Exit(1)
	}
}

func printDaemonFailureStderr(res daemon.Response) {
	if res.Error != "" {
		fmt.Fprintf(os.Stderr, "cantrip: %s\n", res.Error)
	} else if res.Note != "" {
		fmt.Fprintf(os.Stderr, "cantrip: %s\n", res.Note)
	} else if res.Canceled {
		fmt.Fprintln(os.Stderr, "cantrip: canceled")
	}
}

type runtimePaths struct {
	install.Paths
	RuntimeDir  string `json:"runtime_dir"`
	DaemonSock  string `json:"daemon_sock"`
	OverlaySock string `json:"overlay_sock"`
	StateFile   string `json:"state_file"`
}

func resolveRuntimePaths() (paths runtimePaths, err error) {
	paths.RuntimeDir, err = platform.ValidatedRuntimeDir()
	if err != nil {
		return paths, err
	}
	paths.DaemonSock = config.DaemonSockPath()
	paths.OverlaySock = config.OverlaySockPath()
	paths.StateFile = config.StateFilePath()
	for _, path := range []string{paths.StateFile, paths.DaemonSock, paths.OverlaySock} {
		if err := platform.ValidateSocketPath(path); err != nil {
			return paths, fmt.Errorf("unsafe runtime path %s: %w", path, err)
		}
	}
	paths.Paths, err = install.Resolve()
	return paths, err
}

func runPaths(args []string) {
	// The Linux setup preflight compares these paths without creating runtime directories.
	if slices.Equal(args, []string{"--setup"}) {
		printJSON(map[string]string{
			"setup_record": setupStore().Path,
			"config":       config.DefaultConfigPath(),
			"hypr_lua":     config.DefaultHyprLuaPath(),
			"daemon_sock":  config.DaemonSockPath(),
			"overlay_sock": config.OverlaySockPath(),
		})
		return
	}
	fs := flag.NewFlagSet("paths", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	paths, err := resolveRuntimePaths()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cantrip:", err)
		os.Exit(1)
	}
	store := config.ThemeStore()
	configPath := config.DefaultConfigPath()
	if *asJSON {
		printJSON(struct {
			runtimePaths
			ConfigPath     string `json:"config_path"`
			ThemesDir      string `json:"themes_dir"`
			ThemesCacheDir string `json:"themes_cache_dir"`
			ThemesCacheID  string `json:"themes_cache_id"`
		}{paths, configPath, store.Sources, store.Cache, store.CacheIdentity()})
		return
	}
	fmt.Printf("runtime_dir  %s\n", paths.RuntimeDir)
	fmt.Printf("daemon_sock  %s\n", paths.DaemonSock)
	fmt.Printf("overlay_sock %s\n", paths.OverlaySock)
	fmt.Printf("state_file   %s\n", paths.StateFile)
	fmt.Printf("config_path  %s\n", configPath)
}

func isTTY() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := os.Stdout.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

func ansi(code, text string) string {
	if !isTTY() {
		return text
	}
	return "\033[" + code + "m" + text + "\033[0m"
}

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	noHealth := fs.Bool("no-health", false, "skip local/remote ASR readiness probes")
	_ = fs.Parse(args)

	cfgPath := config.DefaultConfigPath()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		cfg = config.Default()
	}

	res, err := daemon.SendCommand(config.DaemonSockPath(), "status")
	daemonRunning := err == nil && res.State != nil
	overlaySock := config.OverlaySockPath()
	overlayRunning := false
	if platform.ValidateSocketPath(overlaySock) == nil {
		// A stale socket can outlive the overlay. Connect without sending a frame.
		if conn, err := net.DialTimeout("unix", overlaySock, time.Second); err == nil {
			overlayRunning = true
			_ = conn.Close()
		}
	}

	setupStatus, setupErr := setupStore().Status()
	setupMessage := setupStatus.Message
	if setupErr != nil {
		setupMessage = setupErr.Error()
	}
	var health map[string]asr.HealthResult
	if !*noHealth {
		health = asr.CheckAllHealth(context.Background(), cfg, 2*time.Second)
	}

	if *asJSON {
		out := map[string]any{
			"daemon_running":  daemonRunning,
			"overlay_running": overlayRunning,
			"config_path":     cfgPath,
			"hotkey":          cfg.Hotkey,
			"state":           res.State,
			"health":          health,
			"setup":           setupStatus,
		}
		if setupErr != nil {
			out["setup_error"] = setupMessage
		}
		printJSON(out)
		return
	}

	phase := "stopped"
	if daemonRunning {
		phase = res.State.Phase
	}
	badge := map[string]string{
		"idle":         ansi("32;1", "● IDLE"),
		"listening":    ansi("35;1", "◉ LISTENING"),
		"transcribing": ansi("36;1", "◌ TRANSCRIBING"),
		"stopped":      ansi("31;1", "○ STOPPED"),
	}[phase]
	if badge == "" {
		badge = strings.ToUpper(phase)
	}

	fmt.Printf("%s  %s\n", ansi("1", "cantrip"), badge)
	fmt.Println(ansi("2", strings.Repeat("─", 54)))
	row := func(k, v string) {
		fmt.Printf("  %s %s\n", ansi("2", fmt.Sprintf("%-11s", k)), v)
	}
	row("daemon", boolWord(daemonRunning, "running", "stopped"))
	if setupMessage != "" {
		row("setup", setupMessage)
	}
	row("overlay", boolWord(overlayRunning, "ready", "stopped"))
	row("hotkey", cfg.Hotkey)
	if daemonRunning {
		row("glow", res.State.GlowTarget+" · "+res.State.GlowStyle)
		if res.State.RequestedStyle != "" {
			row("requested", res.State.RequestedStyle)
		}
	} else {
		row("glow", cfg.GlowTarget+" · "+cfg.GlowStyle)
	}
	row("paste", cfg.PasteMode)
	row("sounds", boolWord(cfg.Sounds, "on", "off"))
	asrMode := cfg.EffectiveASRMode()
	if asrMode == "auto" {
		row("asr", fmt.Sprintf("auto (prefer %s)", cfg.EffectiveASRPrefer()))
	} else {
		row("asr", asrMode)
	}
	if daemonRunning && res.State.LastASRKind != "" {
		lastVal := res.State.LastASRKind
		if res.State.LastASRFallback {
			lastVal += " (fallback)"
		}
		row("last asr", lastVal)
	}
	localEp, localModel := cfg.ResolvedLocalASR()
	remoteEp, remoteModel, _ := cfg.ResolvedRemoteASR()
	if platform.IsBundledLocalASR(localEp) {
		localEp = "Cantrip.app"
	}
	if health != nil {
		if lh, ok := health["local"]; ok {
			if lh.Bundled {
				detail := ansi("2", lh.Detail)
				if lh.OK {
					detail = ansi("32", fmt.Sprintf("ready (%d ms)", lh.LatencyMs))
				}
				row("local asr", fmt.Sprintf("%s · %s · %s", detail, localModel, localEp))
			} else if lh.OK {
				row("local asr", fmt.Sprintf("%s · %s", ansi("32", fmt.Sprintf("online (%d ms)", lh.LatencyMs)), localModel))
			} else {
				row("local asr", fmt.Sprintf("%s · %s", ansi("2", "offline"), localEp))
			}
		}
		if rh, ok := health["remote"]; ok && remoteEp != "" {
			if rh.OK {
				row("remote asr", fmt.Sprintf("%s · %s", ansi("32", fmt.Sprintf("online (%d ms)", rh.LatencyMs)), remoteModel))
			} else {
				row("remote asr", fmt.Sprintf("%s · %s", ansi("33", fmt.Sprintf("offline (%s)", rh.Detail)), remoteEp))
			}
		}
	} else {
		row("local asr", fmt.Sprintf("%s (%s)", localModel, localEp))
		if remoteEp != "" {
			row("remote asr", fmt.Sprintf("%s (%s)", remoteModel, remoteEp))
		}
	}
	cleanupEnabled, cleanupModel := cfg.PostProcess.Enabled, cfg.PostProcess.ResolvedModel()
	if daemonRunning {
		cleanupEnabled, cleanupModel = res.State.PostProcessEnabled, res.State.PostProcessModel
	}
	if cleanupEnabled {
		if daemonRunning && res.State.PostProcessDegraded {
			cleanupModel += " · " + ansi("33", "degraded (skipped until it works again)")
		}
		row("cleanup", cleanupModel)
	} else {
		row("cleanup", ansi("2", "off"))
	}
	row("config", cfgPath)

	if daemonRunning && res.State.LastText != "" {
		preview := res.State.LastText
		if len(preview) > 72 {
			end := 71
			for !utf8.RuneStart(preview[end]) {
				end--
			}
			preview = preview[:end] + "…"
		}
		row("last", fmt.Sprintf("%q (%d ms)", preview, res.State.LastLatencyMs))
	}
	if daemonRunning && res.State.LastError != "" {
		fmt.Printf("  %s %s\n", ansi("31", fmt.Sprintf("%-11s", "error")), res.State.LastError)
	}
	if daemonRunning && res.State.ThemeError != "" {
		row("theme error", res.State.ThemeError)
	}
}

func boolWord(b bool, t, f string) string {
	if b {
		return t
	}
	return f
}

func runConfig(args []string) {
	cfgPath := config.DefaultConfigPath()

	action := "edit"
	if len(args) > 0 {
		action = args[0]
	}

	if action == "init-local" {
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "Usage: cantrip config init-local")
			os.Exit(2)
		}
		if err := config.EnsureLocalFile(cfgPath); err != nil {
			fmt.Fprintf(os.Stderr, "cantrip: %v\n", err)
			os.Exit(1)
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cantrip: invalid config in %s: %v\n", cfgPath, err)
			os.Exit(1)
		}
		targets := asr.ResolveTargets(cfg)
		if len(targets) == 0 {
			fmt.Fprintln(os.Stderr, "cantrip: no recognizer configured; check the [asr] settings before retrying setup")
			os.Exit(1)
		}
		bundledEndpoint, bundledModel := config.Default().ResolvedLocalASR()
		endpoint, model := cfg.ResolvedLocalASR()
		// Setup compares these effective settings on every run, even if a prior
		// run created the local-only config but did not complete installation.
		printJSON(map[string]any{
			"bundled":             targets[0].Kind == "local" && endpoint == bundledEndpoint && model == bundledModel,
			"asr_mode":            cfg.EffectiveASRMode(),
			"asr_prefer":          cfg.EffectiveASRPrefer(),
			"local_endpoint":      endpoint,
			"local_model":         model,
			"postprocess_enabled": cfg.PostProcess.Enabled,
		})
		return
	}

	if action != "set" {
		if err := config.EnsureFile(cfgPath); err != nil {
			fmt.Fprintf(os.Stderr, "cantrip: %v\n", err)
			os.Exit(1)
		}
	}

	switch action {
	case "path":
		fmt.Println(cfgPath)
	case "show":
		b, err := os.ReadFile(cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cantrip: %v\n", err)
			os.Exit(1)
		}
		fmt.Print(string(b))
	case "set":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: cantrip config set <key> <value>")
			os.Exit(2)
		}
		jsonThemeSelection := args[1] == "glow_style" && slices.Equal(args[3:], []string{"--json"})
		var selection themeSelectionResult
		fail := func(err error) {
			if jsonThemeSelection {
				selection.Error = err.Error()
				printJSON(selection)
			}
			fmt.Fprintln(os.Stderr, "cantrip:", err)
			os.Exit(1)
		}
		var thumbnailRequest *themes.ThumbnailRef
		if slug, custom := themes.CustomSlug(args[2]); args[1] == "glow_style" && custom {
			artifact, err := prepareConfiguredTheme(config.ThemeStore(), args[2], slug)
			if err != nil {
				fail(err)
			}
			defer artifact.Close()
			ref := themes.CustomThumbnail(args[2], artifact.SourceRevision())
			thumbnailRequest = &ref
		}
		if err := config.UpdateKey(cfgPath, args[1], args[2]); err != nil {
			fail(err)
		}
		selection.Saved, selection.ThumbnailRequest = true, thumbnailRequest
		reloadRes, err := syncAndReload(cfgPath, fmt.Sprintf("%s in %s", args[1], cfgPath))
		selection.Reloaded = reloadRes.OK
		if err != nil {
			fail(err)
		}
		if jsonThemeSelection {
			printJSON(selection)
			return
		}
		if strings.TrimSpace(args[1]) == "asr.mode" && reloadRes.State != nil {
			want := strings.TrimSpace(args[2])
			effective := strings.TrimSpace(reloadRes.State.ASRMode)
			if effective != "" && effective != want {
				fmt.Fprintf(os.Stderr, "cantrip: saved asr.mode = %s, but the running daemon is using asr.mode = %s (CANTRIP_ASR_MODE in its environment overrides the config file)\n", want, effective)
				os.Exit(1)
			}
		}
		fmt.Println(formatConfigSetLine(args[1], args[2], cfgPath))
	case "edit":
		editorVal := os.Getenv("EDITOR")
		if editorVal == "" {
			editorVal = os.Getenv("VISUAL")
		}
		cmdParts := config.ResolveEditorCommand(editorVal, cfgPath)
		for {
			ec := exec.Command(cmdParts[0], cmdParts[1:]...)
			ec.Stdin = os.Stdin
			ec.Stdout = os.Stdout
			ec.Stderr = os.Stderr
			if err := ec.Run(); err != nil {
				fmt.Fprintf(os.Stderr, "cantrip: editor failed: %v\n", err)
				os.Exit(1)
			}
			if _, err := config.Load(cfgPath); err != nil {
				fmt.Fprintf(os.Stderr, "\n%s\n", ansi("31;1", fmt.Sprintf("Config error in %s: %v", cfgPath, err)))
				if !isTTY() {
					os.Exit(1)
				}
				fmt.Print("Press Enter to re-edit (Ctrl+C to keep file as-is)... ")
				_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
				continue
			}
			break
		}
		if _, err := syncAndReload(cfgPath, cfgPath); err != nil {
			fmt.Fprintf(os.Stderr, "cantrip: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown config action %q (use: edit | show | path | set | init-local)\n", action)
		os.Exit(2)
	}
}

func formatConfigSetLine(key, value, cfgPath string) string {
	if config.IsSecretKey(key) {
		return fmt.Sprintf("Updated %s in %s", key, cfgPath)
	}
	if _, custom := themes.CustomSlug(value); key == "glow_style" && custom {
		return fmt.Sprintf("Configured %s = %s in %s (not GPU confirmation)", key, value, cfgPath)
	}
	return fmt.Sprintf("Updated %s = %s in %s", key, value, cfgPath)
}

func syncAndReload(cfgPath, savedDesc string) (daemon.Response, error) {
	var bindErr error
	if cfg, err := config.Load(cfgPath); err == nil {
		paths, err := install.Resolve()
		if err != nil {
			bindErr = err
		} else {
			_, bindErr = platform.SyncBinding(config.DefaultHyprLuaPath(), cfg.Hotkey, paths.BindingCLI(), true)
		}
	}
	res, err := daemon.SendCommand(config.DaemonSockPath(), "reload")
	if bindErr != nil {
		bindErr = fmt.Errorf("saved %s, but hotkey binding is not active: %w", savedDesc, bindErr)
	}
	return res, errors.Join(bindErr, checkDaemonReload(savedDesc, res, err))
}

func isDaemonAbsentErr(err error) bool {
	if err == nil {
		return false
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "dial" {
		return false
	}
	return platform.IsHostAbsentErr(&platform.HostDialError{Err: opErr})
}

func checkDaemonReload(savedDesc string, res daemon.Response, err error) error {
	if err != nil {
		if isDaemonAbsentErr(err) {
			return nil
		}
		return fmt.Errorf("saved %s, but the running daemon did not reload: %v", savedDesc, err)
	}
	if !res.OK {
		reason := strings.TrimSpace(res.Error)
		if reason == "" {
			reason = strings.TrimSpace(res.Note)
		}
		if reason == "" {
			reason = "reload failed"
		}
		return fmt.Errorf("saved %s, but the running daemon did not reload: %s", savedDesc, reason)
	}
	return nil
}

func runDemo(args []string) {
	fs := flag.NewFlagSet("demo", flag.ExitOnError)
	seconds := fs.Float64("seconds", 5.0, "demo duration in seconds")
	targetMode := fs.String("target", "", "window | monitor (defaults to config)")
	styleOverride := fs.String("style", "", strings.Join(config.GlowStyles, " | ")+" (defaults to config; custom themes use theme dev)")
	_ = fs.Parse(args)

	cfg, err := config.Load(config.DefaultConfigPath())
	if err != nil {
		cfg = config.Default()
	}
	tMode := *targetMode
	if tMode == "" {
		tMode = cfg.GlowTarget
	}
	style := *styleOverride
	if style == "" {
		style = cfg.GlowStyle
	}
	if _, custom := themes.CustomSlug(style); custom {
		fmt.Fprintf(os.Stderr, "cantrip: use `cantrip theme dev %s` to preview a custom theme\n", style)
		os.Exit(1)
	}
	if style == config.NoGlow {
		fmt.Fprintln(os.Stderr, "cantrip: the glow is off; choose one for the demo with --style")
		os.Exit(1)
	}
	if !slices.Contains(config.GlowStyles, style) {
		fmt.Fprintf(os.Stderr, "cantrip: unknown built-in style %q\n", style)
		os.Exit(1)
	}

	target := platform.CurrentTarget(tMode)
	ov := overlay.NewClient(config.OverlaySockPath())
	defer ov.Close()
	if err := ov.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "cantrip: unsafe overlay socket path: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("[cantrip] live soundwave demo (%.1fs, style=%s, target=%s on %s)\n", *seconds, style, tMode, target.Monitor)
	stream, err := audio.StartCapture(16000)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cantrip: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		ov.Send(overlay.Message{
			State:   "idle",
			Monitor: target.Monitor,
			Rect:    target.Rect,
			Radius:  target.Radius,
			Style:   style,
			Instant: true,
		})
		stream.Stop()
		_ = stream.Close()
	}()

	ov.Send(overlay.Message{
		State:   "listening",
		Level:   0.10,
		Monitor: target.Monitor,
		Rect:    target.Rect,
		Radius:  target.Radius,
		Style:   style,
	})

	dur := time.Duration(*seconds * float64(time.Second))
	stopTimer := time.AfterFunc(dur, func() {
		stream.Stop()
	})
	defer stopTimer.Stop()

	buf := make([]byte, 1024) // 32ms @ 16kHz s16le
	analyzer := audio.NewStreamAnalyzer()
	deadline := time.Now().Add(dur)
	for time.Now().Before(deadline) {
		n, err := io.ReadFull(stream, buf)
		if n > 0 {
			frame := analyzer.Analyze(buf[:n], 16000, cfg.NoiseFloor)
			ov.Send(overlay.Message{
				State:   "listening",
				Level:   frame.Level,
				Monitor: target.Monitor,
				Rect:    target.Rect,
				Radius:  target.Radius,
				Style:   style,
				Bands:   frame.Bands[:],
				Wave:    frame.Wave[:],
			})
		}
		if err != nil {
			break
		}
	}
	fmt.Println("[cantrip] done.")
}
