package themes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	renderSchema     = 1
	renderWidth      = 480
	renderHeight     = 270
	renderFrameCount = 3
	maxRenderRequest = 8 << 10
	maxRenderPNG     = 2 << 20
	renderPrepBudget = 12 * time.Second
	renderDrawBudget = 10 * time.Second
)

var (
	ErrRendererUnavailable = errors.New("theme renderer unavailable")
	errThemeCheck          = errors.New("theme check failed")
)

// The private native wire contract is documented in render-protocol.md.
type renderRequest struct {
	Schema       int                           `json:"schema"`
	Width        int                           `json:"width"`
	Height       int                           `json:"height"`
	BuiltinIndex *int                          `json:"builtin_index,omitempty"`
	Custom       *renderArtifact               `json:"custom,omitempty"`
	Uniforms     renderUniforms                `json:"uniforms"`
	Frames       [renderFrameCount]renderFrame `json:"frames"`
}

type renderArtifact struct {
	CacheRoot string `json:"cache_root"`
	Leaf      string `json:"leaf"`
}

type renderUniforms struct {
	Opacity   float32    `json:"opacity"`
	Time      float32    `json:"time"`
	Radius    float32    `json:"radius"`
	Rect      [4]float32 `json:"rect"`
	Accent    [4]float32 `json:"accent"`
	Secondary [4]float32 `json:"secondary"`
	Highlight [4]float32 `json:"highlight"`
	Warm      [4]float32 `json:"warm"`
}

type renderFrame struct {
	Level float32     `json:"level"`
	Bands [4]float32  `json:"bands"`
	Extra [4]float32  `json:"extra"`
	Wave  [32]float32 `json:"wave"`
}

func renderRecipe() renderRequest {
	wave := [32]float32{
		0, 0.12, 0.29, 0.46, 0.58, 0.59, 0.47, 0.31,
		0.13, -0.04, -0.22, -0.36, -0.45, -0.46, -0.37, -0.2,
		0, 0.19, 0.41, 0.61, 0.69, 0.64, 0.47, 0.24,
		0, -0.18, -0.34, -0.48, -0.53, -0.47, -0.33, -0.16,
	}
	return renderRequest{
		Schema: renderSchema, Width: renderWidth, Height: renderHeight,
		Uniforms: renderUniforms{
			Opacity: 1, Time: 1.75, Radius: 12, Rect: [4]float32{40, 36, 400, 198},
			Accent: [4]float32{0.25, 0.6, 1, 1}, Secondary: [4]float32{0.65, 0.3, 0.9, 1},
			Highlight: [4]float32{0.7, 0.9, 1, 1}, Warm: [4]float32{1, 0.55, 0.25, 1},
		},
		Frames: [renderFrameCount]renderFrame{
			{Level: 0.1, Bands: [4]float32{0.1, 0.2, 0.15, 0.05}, Extra: [4]float32{0.2, 0, 0.05, 1.25}, Wave: wave},
			{Level: 0.5, Bands: [4]float32{0.35, 0.65, 0.5, 0.25}, Extra: [4]float32{0.6, 0, 0.25, 1.25}, Wave: wave},
			{Level: 0.9, Bands: [4]float32{0.7, 0.95, 0.8, 0.5}, Extra: [4]float32{1, 0, 0.55, 1.25}, Wave: wave},
		},
	}
}

// RenderPNG draws the current revision of a canonical theme ID using the
// installed helper. The returned strip has already been decoded and checked.
func (s Store) RenderPNG(ctx context.Context, helper, id string) ([]byte, error) {
	return s.renderPNGRevision(ctx, helper, id, nil)
}

func (s Store) renderPNGRevision(ctx context.Context, helper, id string, expected *[32]byte) ([]byte, error) {
	index := slices.Index(renderOrder[:], id)
	slug, custom := CustomSlug(id)
	if index < 0 && !custom {
		return nil, fmt.Errorf("invalid theme ID %q; use a built-in ID or custom/<slug>", id)
	}
	if !filepath.IsAbs(helper) {
		return nil, fmt.Errorf("%w; use the installed Cantrip CLI", ErrRendererUnavailable)
	}
	if _, err := exec.LookPath(helper); err != nil {
		return nil, fmt.Errorf("%w: %w; install a matching Cantrip renderer", ErrRendererUnavailable, err)
	}

	req := renderRecipe()
	if custom {
		if expected == nil {
			revision, err := s.SourceRevision(slug)
			if err != nil {
				return nil, fmt.Errorf("render %s: %w", id, err)
			}
			expected = &revision
		}
		prepCtx, cancel := context.WithTimeout(ctx, renderPrepBudget)
		artifact, err := s.PrepareRevision(prepCtx, NativeTarget(), slug, *expected)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("prepare %s: %w", id, err)
		}
		defer artifact.Close()
		if err := s.CheckPreparedSource(slug, artifact); err != nil {
			return nil, err
		}
		req.Custom = &renderArtifact{CacheRoot: canonicalRoot(s.Cache), Leaf: artifact.Leaf}
	} else {
		req.BuiltinIndex = &index
	}
	data, err := drawRenderPNG(ctx, helper, req)
	if err != nil {
		return nil, fmt.Errorf("render %s: %w", id, err)
	}
	return data, nil
}

// RenderPNGFile publishes a fully validated strip without replacing any entry.
func (s Store) RenderPNGFile(ctx context.Context, helper, id, path string) error {
	_, err := s.renderPNGFile(ctx, helper, id, path, nil)
	return err
}

func (s Store) renderPNGFile(ctx context.Context, helper, id, path string, expected *[32]byte) ([]byte, error) {
	outputError := func(err error) ([]byte, error) {
		return nil, fmt.Errorf("cannot write %q: %w; choose a new file in a writable directory with --out", path, err)
	}
	dir, leaf := filepath.Split(path)
	if leaf == "" || leaf == "." || leaf == ".." {
		return outputError(errors.New("expected a new file path"))
	}
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return outputError(err)
	}
	defer root.Close()
	if _, err := root.Lstat(leaf); err == nil {
		return outputError(os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return outputError(err)
	}
	data, err := s.renderPNGRevision(ctx, helper, id, expected)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// The compiler prunes its own staging namespace, even if --out points into the cache.
	if err := publishThemeFile(root, ".cantrip-render-", leaf, data, root.Link); err != nil {
		return outputError(err)
	}
	return data, nil
}

var errRenderOutputTooLarge = fmt.Errorf("renderer PNG exceeds %d bytes", maxRenderPNG)

type renderOutput struct {
	buffer   bytes.Buffer
	tooLarge bool
}

func (o *renderOutput) Write(p []byte) (int, error) {
	if len(p) > maxRenderPNG-o.buffer.Len() {
		o.tooLarge = true
		return 0, errRenderOutputTooLarge
	}
	return o.buffer.Write(p)
}

func drawRenderPNG(ctx context.Context, helper string, req renderRequest) ([]byte, error) {
	input, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(input) > maxRenderRequest {
		return nil, fmt.Errorf("renderer request exceeds %d bytes", maxRenderRequest)
	}
	ctx, cancel := context.WithTimeout(ctx, renderDrawBudget)
	defer cancel()
	cmd := exec.CommandContext(ctx, helper, "--render-theme")
	cmd.WaitDelay = 100 * time.Millisecond
	cmd.Stdin = bytes.NewReader(input)
	var output renderOutput
	var diag boundedDiagnostics
	cmd.Stdout, cmd.Stderr = &output, &diag
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.tooLarge {
		return nil, errRenderOutputTooLarge
	}
	if err != nil {
		var exit *exec.ExitError
		var start *os.PathError
		if errors.As(err, &start) || (errors.As(err, &exit) && exit.ExitCode() == 2) {
			err = fmt.Errorf("%w: %w", ErrRendererUnavailable, err)
		} else if req.Custom != nil && exit != nil && exit.ExitCode() == 3 {
			err = fmt.Errorf("%w: %w", errThemeCheck, err)
		}
		text := strings.TrimSpace(diag.buffer.String())
		if diag.discarded {
			text += "\n(diagnostics truncated)"
		}
		if text != "" {
			err = fmt.Errorf("%w: %s", err, text)
		}
		return nil, err
	}

	data := output.buffer.Bytes()
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid renderer PNG: %w", err)
	}
	if cfg.Width != req.Width*len(req.Frames) || cfg.Height != req.Height {
		return nil, fmt.Errorf("expected a %dx%d renderer PNG, got %dx%d", req.Width*len(req.Frames), req.Height, cfg.Width, cfg.Height)
	}
	// DecodeConfig checked the first IHDR. Its bit depth and color type must be 8-bit RGBA.
	if data[24] != 8 || data[25] != 6 {
		return nil, errors.New("expected an RGBA8 renderer PNG")
	}
	reader := bytes.NewReader(data)
	if _, err := png.Decode(reader); err != nil {
		return nil, fmt.Errorf("invalid renderer PNG: %w", err)
	}
	if reader.Len() != 0 {
		return nil, errors.New("unexpected data after renderer PNG")
	}
	return data, nil
}
