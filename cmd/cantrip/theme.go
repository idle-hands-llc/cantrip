package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/daemon"
	"github.com/idle-hands-llc/cantrip/internal/install"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

const themeUsage = `Usage: cantrip theme <command>

  list [--json]                        List built-in and discovered custom themes
  path                                 Print the source directory and refresh the author kit
  spec                                 Print the v1 fragment guide
  new <slug>                           Create a starter, without overwriting
  fork <builtin|custom/slug> <new>      Copy artwork into a new editable theme
  check <slug|custom/slug|./file.frag>  Check compilation/translation, not GPU rendering
  thumbnail <id> --revision <rev> [--allow-custom] [--retry]
                                       Cache one still; --allow-custom executes local shader code
  render <builtin|custom/slug> --out <new.png>
                                       Draw a transparent 1440×270 PNG offscreen:
                                       three 480×270 views, quiet, conversational, loud
  dev <slug|custom/slug> [--sim] [--target window|monitor]
                                       Preview saves with a running daemon and overlay

Example: cantrip theme dev my-theme --sim --target monitor
Ctrl-C ends the preview. --sim does not use the microphone or recognition.
Save a checked choice with: cantrip config set glow_style custom/my-theme
`

type themeCatalog struct {
	BuiltinStyles          []themeCatalogRow `json:"builtin_styles"`
	CustomStyles           []themeCatalogRow `json:"custom_styles"`
	ShortList              []string          `json:"short_list"`
	ConfiguredStyle        string            `json:"configured_style"`
	MissingConfiguredStyle string            `json:"missing_configured_style,omitempty"`
	ConfigurationError     string            `json:"configuration_error,omitempty"`
	DiscoveryError         string            `json:"discovery_error,omitempty"`
}

type themeCatalogRow struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	SourcePath     string                 `json:"source_path,omitempty"`
	Status         string                 `json:"status"` // Legacy status, not a current-revision verdict.
	Error          string                 `json:"error,omitempty"`
	Thumbnail      themes.ThumbnailResult `json:"thumbnail"`
	RunningSession *themeRunningSession   `json:"running_session,omitempty"`
}

type themeRunningSession struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func runTheme(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: cantrip theme <command>; run `cantrip theme --help`")
	}
	helpArgs := args
	if args[0] == "render" && len(args) == 4 && args[2] == "--out" {
		helpArgs = args[:1] // In the complete form, ID and output are literal arguments.
	}
	if slices.Contains(helpArgs, "--help") || slices.Contains(helpArgs, "-h") || args[0] == "help" {
		fmt.Print(themeUsage)
		return nil
	}
	command, args := args[0], args[1:]
	store := config.ThemeStore()
	switch command {
	case "list":
		if len(args) == 0 || (len(args) == 1 && args[0] == "--json") {
			return listThemes(store, len(args) != 0)
		}
	case "path":
		if len(args) == 0 {
			if err := store.EnsureGuide(); err != nil {
				return err
			}
			refreshThemeAuthorKit(store)
			fmt.Println(store.SourceDir())
			return nil
		}
	case "spec":
		if len(args) == 0 {
			fmt.Print(themes.Spec())
			return nil
		}
	case "new":
		if len(args) == 1 {
			return createTheme(store, args[0], themes.StarterSource())
		}
	case "fork":
		if len(args) == 2 {
			var source []byte
			var err error
			if slug, custom := themes.CustomSlug(args[0]); custom {
				source, err = store.ReadSource(slug)
			} else {
				source, err = themes.BuiltinSource(args[0])
			}
			if err != nil {
				return err
			}
			return createTheme(store, args[1], source)
		}
	case "check":
		if len(args) == 1 {
			return checkTheme(store, args[0])
		}
	case "thumbnail":
		return thumbnailTheme(store, args)
	case "render":
		if len(args) != 3 || args[1] != "--out" || args[2] == "" {
			return errors.New("usage: cantrip theme render <builtin|custom/slug> --out <new.png>")
		}
		paths, err := install.Resolve()
		if err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		return themeThumbnails(store, paths).Export(ctx, args[0], args[2])
	case "dev":
		return devTheme(store, args)
	}
	return fmt.Errorf("invalid theme %s command; run `cantrip theme --help`", command)
}

func refreshThemeAuthorKit(store themes.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := store.RefreshAuthorKit(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "cantrip: cannot refresh theme author kit: %v; if an entry conflicts, move it aside and run `cantrip theme path` to retry\n", err)
	}
}

func localThemeRoots(store themes.Store) daemon.ThemeRoots {
	return daemon.ThemeRoots{Sources: store.Sources, Cache: store.Cache}
}

func listThemes(store themes.Store, asJSON bool) error {
	rows, err := store.DiscoverRevisions()
	var discoveryError string
	if err != nil {
		discoveryError = fmt.Sprintf("cannot discover custom themes: %v", err)
		fmt.Fprintln(os.Stderr, "cantrip:", discoveryError)
	}
	paths, _ := install.Resolve()
	cache := themeThumbnails(store, paths)
	var known *daemon.StateSnapshot
	if len(rows) != 0 {
		res, _ := daemon.QueryThemeStatus(config.DaemonSockPath())
		if res.OK && res.ThemeRoots != nil && *res.ThemeRoots == localThemeRoots(store) {
			known = res.State
		}
	}
	cfgPath := config.DefaultConfigPath()
	cfg, cfgErr := config.Load(cfgPath)
	catalog := themeCatalog{
		BuiltinStyles:   make([]themeCatalogRow, 0, len(config.GlowStyles)),
		CustomStyles:    make([]themeCatalogRow, 0, len(rows)),
		ConfiguredStyle: cfg.GlowStyle,
		DiscoveryError:  discoveryError,
	}
	if cfgErr != nil {
		catalog.ConfigurationError = fmt.Sprintf("configuration error in %s: %v", cfgPath, cfgErr)
		fmt.Fprintln(os.Stderr, "cantrip:", catalog.ConfigurationError)
	}
	available := make(map[string]bool, len(config.GlowStyles)+len(rows))
	for _, id := range config.GlowStyles {
		catalog.BuiltinStyles = append(catalog.BuiltinStyles, themeCatalogRow{ID: id, Name: displayThemeName(id), Status: "builtin", Thumbnail: cache.Status(cache.BuiltinThumbnail(id))})
		available[id] = true
	}
	for _, entry := range rows {
		slug, _ := themes.CustomSlug(entry.ID)
		row := themeCatalogRow{ID: entry.ID, Name: displayThemeName(slug), SourcePath: entry.SourcePath, Status: "unchecked"}
		if known != nil && entry.ID == known.ThemeStyle && known.ThemeStatus != "" {
			row.Status, row.Error = known.ThemeStatus, known.ThemeError
			row.RunningSession = &themeRunningSession{Status: known.ThemeStatus, Error: known.ThemeError}
		}
		if entry.SourceError != nil {
			row.Thumbnail = themes.ThumbnailSourceError(entry.ID, entry.SourceError)
		} else {
			row.Thumbnail = cache.Status(themes.CustomThumbnail(entry.ID, entry.Revision))
		}
		catalog.CustomStyles = append(catalog.CustomStyles, row)
		available[entry.ID] = true
	}
	catalog.ShortList = shortThemeList(cfg.GlowStyle, config.ThemeHistory(), config.GlowStyles, available)
	if _, custom := themes.CustomSlug(cfg.GlowStyle); custom && !available[cfg.GlowStyle] {
		catalog.MissingConfiguredStyle = cfg.GlowStyle
	}
	if asJSON {
		printJSON(catalog)
		return nil
	}
	fmt.Println("Built-in themes:")
	for _, row := range catalog.BuiltinStyles {
		fmt.Printf("  %s\t%s\n", row.ID, row.Name)
	}
	fmt.Println("Custom themes:")
	for _, row := range catalog.CustomStyles {
		fmt.Printf("  %s\t%s\t%s\t%s\n", row.ID, row.Name, row.Thumbnail.Status, row.SourcePath)
		if row.Thumbnail.Diagnostic != "" {
			fmt.Printf("    %s\n", row.Thumbnail.Diagnostic)
		}
		if row.RunningSession != nil {
			fmt.Printf("    Running session: %s %s\n", row.RunningSession.Status, row.RunningSession.Error)
		}
	}
	return nil
}

func shortThemeList(current string, history, builtins []string, available map[string]bool) []string {
	const limit = 7
	ordered := make([]string, 0, limit)
	for _, group := range [][]string{{current}, history, builtins} {
		for _, id := range group {
			if available[id] && !slices.Contains(ordered, id) {
				ordered = append(ordered, id)
				if len(ordered) == limit {
					return ordered
				}
			}
		}
	}
	return ordered
}

func displayThemeName(slug string) string {
	return strings.ToUpper(slug[:1]) + slug[1:]
}

func createTheme(store themes.Store, slug string, source []byte) error {
	if !themes.ValidSlug(slug) {
		return fmt.Errorf("invalid theme slug %q", slug)
	}
	if err := store.EnsureGuide(); err != nil {
		return err
	}
	refreshThemeAuthorKit(store)
	path, err := store.WriteSource(slug, source)
	if err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}

func authorThemeSlug(input string) (string, bool) {
	if themes.ValidSlug(input) {
		return input, true
	}
	return themes.CustomSlug(input)
}

func checkTheme(store themes.Store, input string) error {
	var source []byte
	var err error
	name := input
	if slug, custom := authorThemeSlug(input); custom {
		name = slug + ".frag"
		source, err = store.ReadSource(slug)
	} else if !strings.HasPrefix(input, "custom/") && (strings.ContainsRune(input, filepath.Separator) || filepath.Ext(input) == ".frag") {
		source, err = themes.ReadSourceFile(input)
	} else {
		return fmt.Errorf("expected a custom slug or explicit file path, got %q", input)
	}
	if err != nil {
		return err
	}
	if _, err := themes.Compile(context.Background(), themes.NativeTarget(), name, source); err != nil {
		return err
	}
	fmt.Printf("Checked %s (compilation/translation only, not GPU rendering)\n", name)
	return nil
}

func devTheme(store themes.Store, args []string) error {
	fs := flag.NewFlagSet("theme dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sim := fs.Bool("sim", false, "simulate speech instead of using the microphone")
	target := fs.String("target", "", "window or monitor (defaults to configured target)")
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		// The author loop uses `theme dev SLUG --sim --target monitor`.
		args = append(slices.Clone(args[1:]), args[0])
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	slug, ok := authorThemeSlug(fs.Arg(0))
	if fs.NArg() != 1 || !ok || (*target != "" && !slices.Contains(config.GlowTargets, *target)) {
		return errors.New("usage: cantrip theme dev <slug> [--sim] [--target window|monitor]")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	return daemon.RunThemeDev(ctx, config.DaemonSockPath(), daemon.ThemeDevRequest{
		Style: "custom/" + slug, Target: *target, Sim: *sim, Roots: localThemeRoots(store),
	}, func(event daemon.ThemeDevEvent) {
		if event.Error != "" {
			fmt.Fprintln(os.Stderr, "cantrip:", event.Error)
		} else {
			fmt.Printf("Prepared %s for preview (not GPU confirmation)\n", event.Style)
		}
	})
}

func prepareConfiguredTheme(store themes.Store, id, slug string) (*themes.Artifact, error) {
	compareDaemon := func() error {
		res, err := daemon.SendCommand(config.DaemonSockPath(), "theme_roots")
		if isDaemonAbsentErr(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("cannot confirm theme roots with the running daemon: %w", err)
		}
		if !res.OK || res.ThemeRoots == nil {
			return errors.New("running daemon does not report theme roots; restart it with this version before selecting custom themes")
		}
		if *res.ThemeRoots != localThemeRoots(store) {
			return daemon.ErrThemeRootMismatch
		}
		return nil
	}
	if err := compareDaemon(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	artifact, err := store.Prepare(ctx, themes.NativeTarget(), slug)
	if err == nil {
		if err := compareDaemon(); err != nil {
			_ = artifact.Close()
			return nil, err
		}
		err = store.CheckPreparedSource(slug, artifact)
		if err != nil {
			_ = artifact.Close()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("cannot configure %s: %w; run `cantrip theme check %s`", id, err, id)
	}
	return artifact, nil
}
