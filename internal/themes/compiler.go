package themes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	compilerBudget   = 10 * time.Second
	maxArtifactBytes = 4 << 20
	maxDiagnostics   = 8 << 10
)

var errCompilerUnavailable = errors.New("theme compiler unavailable")

// Compile returns a Qt shader package or translated MSL. In particular,
// successful MSL translation says nothing about Metal pipeline creation.
func Compile(ctx context.Context, target Target, filename string, source []byte) ([]byte, error) {
	wrapped, name, err := assembleNamed(target, filename, source)
	if err != nil {
		return nil, err
	}
	steps, err := compilerSteps(target)
	if err != nil {
		return nil, err
	}
	return compileWrapped(ctx, steps, name, wrapped)
}

func assembleNamed(target Target, filename string, source []byte) (wrapped []byte, name string, err error) {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, filepath.Base(filename))
	if filename == "" {
		name = "theme.frag"
	}
	wrapped, err = Assemble(target, source)
	if directive, ok := err.(unsupportedDirectiveError); ok {
		return nil, name, fmt.Errorf("%s:%d: %w", name, directive.line, err)
	}
	if err != nil {
		return nil, name, fmt.Errorf("%s: %w", name, err)
	}
	return wrapped, name, nil
}

type compilerStep struct {
	tool   string
	args   []string
	output string
}

const compilerInput = "theme.frag"

func compilerSteps(target Target) ([]compilerStep, error) {
	compiler, translator, err := compilerPaths(target)
	if err != nil {
		return nil, err
	}
	if target == QSB {
		const qsb = "theme.qsb"
		return []compilerStep{{compiler, []string{"--glsl", "100 es,120,150", "--hlsl", "50", "--msl", "12", "-o", qsb, compilerInput}, qsb}}, nil
	}
	const spirv, msl = "theme.spv", "theme.msl"
	// Decoration binding maps the GLSL binding directly to Metal buffer(0).
	return []compilerStep{
		{compiler, []string{"-V", "-S", "frag", "-o", spirv, compilerInput}, spirv},
		{translator, []string{spirv, "--msl", "--msl-version", "20100", "--msl-decoration-binding",
			"--rename-entry-point", "main", "cantrip_fragment", "frag", "--output", msl}, msl},
	}, nil
}

func compileWrapped(ctx context.Context, steps []compilerStep, name string, wrapped []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, compilerBudget)
	defer cancel()

	dir, err := os.MkdirTemp("", "cantrip-theme-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, compilerInput), wrapped, 0600); err != nil {
		return nil, err
	}
	for i, step := range steps {
		if err := runCompiler(ctx, dir, step.tool, name, step.args...); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, step.output)
		if i == len(steps)-1 {
			return readArtifact(ctx, path)
		}
		if err := checkArtifact(path); err != nil {
			return nil, err
		}
		name = "" // A translated artifact has no GLSL source positions.
	}
	return nil, fmt.Errorf("no theme compiler steps")
}

func compilerPaths(target Target) (compiler, translator string, err error) {
	if target == QSB {
		if override := os.Getenv("CANTRIP_QSB"); override != "" {
			compiler = findTool(override)
		} else {
			compiler = findTool("/usr/lib/qt6/bin/qsb", "/usr/lib64/qt6/bin/qsb", "qsb")
		}
		if compiler == "" {
			err = fmt.Errorf("%w: qsb unavailable; custom themes require Qt 6 Shader Tools; set CANTRIP_QSB to its qsb executable", errCompilerUnavailable)
		}
		return
	}
	compiler = findTool("/opt/homebrew/bin/glslangValidator", "/usr/local/bin/glslangValidator", "glslangValidator")
	translator = findTool("/opt/homebrew/bin/spirv-cross", "/usr/local/bin/spirv-cross", "spirv-cross")
	if compiler == "" || translator == "" {
		err = fmt.Errorf("%w: custom themes require glslangValidator and spirv-cross; install with `brew install glslang spirv-cross` or put the executables on PATH", errCompilerUnavailable)
	}
	return
}

func findTool(names ...string) string {
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			if abs, err := filepath.Abs(path); err == nil {
				return abs
			}
		}
	}
	return ""
}

func runCompiler(ctx context.Context, dir, tool, sourceName string, args ...string) error {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 100 * time.Millisecond // Don't wait for inherited diagnostic pipes after exit.
	var diag boundedDiagnostics
	cmd.Stdout, cmd.Stderr = &diag, &diag
	err := cmd.Run()
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", filepath.Base(tool), ctx.Err())
	}
	if err != nil {
		var start *os.PathError
		if errors.As(err, &start) {
			return fmt.Errorf("%w: %w", errCompilerUnavailable, err)
		}
		text := diag.buffer.String()
		rejected := false
		if sourceName != "" {
			// Some qsb versions discard linker diagnostics. For glslang, keep
			// source-line errors primary when a syntax error also breaks linking.
			missingBody := strings.Contains(text, "No function definition (body) found:")
			missingRender := missingBody && strings.Contains(text, "\n    render(") && !shaderLocation.MatchString(text)
			rejected = missingBody
			if missingRender {
				text = fmt.Sprintf("%s: check that the fragment defines `vec4 render(Shape s)`\n%s", sourceName, text)
			} else if !diag.discarded && strings.TrimSpace(text) == "Shader baking failed:" {
				rejected = true
				text = fmt.Sprintf("%s: the compiler gave no details; check that `vec4 render(Shape s)` and every function the theme calls are defined\n%s", sourceName, text)
			}
			text = shaderLocation.ReplaceAllStringFunc(text, func(match string) string {
				severity, location, _ := strings.Cut(match, ": ")
				rejected = rejected || severity == "ERROR"
				label, rest, _ := strings.Cut(location, ":")
				switch label {
				case "0":
					label = "v1 wrapper prelude"
				case "1":
					label = sourceName
				case "2":
					label = "v1 wrapper footer"
				}
				return severity + ": " + label + ":" + rest
			})
		}
		if len(text) > maxDiagnostics || diag.discarded {
			text = text[:min(len(text), maxDiagnostics)] + "\n(diagnostics truncated)"
		}
		// A nonzero exit without rejection diagnostics can be an infrastructure
		// failure, such as an unwritable output file.
		var exit *exec.ExitError
		if rejected && errors.As(err, &exit) && exit.ExitCode() > 0 {
			err = fmt.Errorf("%w: %w", errThemeCheck, err)
		}
		return fmt.Errorf("%s: %w\n%s", filepath.Base(tool), err, strings.TrimSpace(text))
	}
	return nil
}

// glslang and qsb report numeric source IDs for the three #line regions.
var shaderLocation = regexp.MustCompile(`(?:ERROR|WARNING): [012]:[0-9]+:`)

type boundedDiagnostics struct {
	buffer    bytes.Buffer
	discarded bool
}

func (d *boundedDiagnostics) Write(p []byte) (int, error) {
	n := min(len(p), maxDiagnostics-d.buffer.Len())
	_, _ = d.buffer.Write(p[:n])
	d.discarded = d.discarded || n < len(p)
	return len(p), nil
}

func checkArtifact(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("compiler did not produce an artifact: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("compiler produced an empty or nonregular artifact")
	}
	if info.Size() > maxArtifactBytes {
		return fmt.Errorf("compiler artifact exceeds %d bytes", maxArtifactBytes)
	}
	return nil
}

func readArtifact(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkArtifact(path); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxArtifactBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxArtifactBytes {
		return nil, fmt.Errorf("compiler artifact exceeds %d bytes", maxArtifactBytes)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}
