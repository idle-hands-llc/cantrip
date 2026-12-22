package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/install"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

func themeThumbnails(store themes.Store, paths install.Paths) themes.ThumbnailCache {
	var shader string
	switch {
	case paths.AppBundle != "":
		bundle := filepath.Join(paths.ShareDir, "CantripApp_CantripApp.bundle")
		shader = filepath.Join(bundle, "Contents", "Resources", "EdgeGlow.metal")
		if _, err := os.Stat(shader); os.IsNotExist(err) {
			shader = filepath.Join(bundle, "EdgeGlow.metal")
		}
	case paths.OverlayDir != "":
		shader = filepath.Join(paths.OverlayDir, "edge-glow.frag.qsb")
	}
	return store.Thumbnails(paths.ThemeRenderer(), shader)
}

func thumbnailTheme(store themes.Store, args []string) error {
	usage := errors.New("usage: cantrip theme thumbnail <id> --revision <revision> [--allow-custom] [--retry]")
	if len(args) == 0 {
		return usage
	}
	id := args[0]
	_, custom := themes.CustomSlug(id)
	if !custom && !slices.Contains(config.GlowStyles, id) {
		return usage
	}
	fs := flag.NewFlagSet("theme thumbnail", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	revision := fs.String("revision", "", "exact catalog revision")
	allowCustom := fs.Bool("allow-custom", false, "approve executing this local custom shader revision")
	retry := fs.Bool("retry", false, "retry a failed draw")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || !themes.ThumbnailRevisionValid(*revision) {
		return usage
	}
	paths, err := install.Resolve()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	printJSON(themeThumbnails(store, paths).Render(ctx, themes.ThumbnailRef{ID: id, Revision: *revision}, *allowCustom, *retry))
	return nil
}

type themeSelectionResult struct {
	Saved            bool                 `json:"saved"`
	Reloaded         bool                 `json:"reloaded"`
	ThumbnailRequest *themes.ThumbnailRef `json:"thumbnail_request,omitempty"`
	Error            string               `json:"error,omitempty"`
}
