// Package themes assembles and compiles portable Cantrip v1 fragments.
package themes

import (
	"bytes"
	_ "embed"
	"fmt"
	"regexp"
	"runtime"
	"unicode/utf8"
)

// Target names the artifact produced by Compile.
type Target string

const (
	QSB            Target = "qsb"
	MSL            Target = "msl"
	maxSourceBytes        = 128 << 10
)

func NativeTarget() Target {
	if runtime.GOOS == "darwin" {
		return MSL
	}
	return QSB
}

//go:embed starter.frag
var starterSource []byte

func StarterSource() []byte { return bytes.Clone(starterSource) }

//go:embed v1-uniforms.glsl
var v1Uniforms string

//go:embed v1-prelude.glsl
var v1Prelude string

//go:embed v1-footer.glsl
var v1Footer string

var (
	lineSplice      = regexp.MustCompile(`\\\n`)
	glslComment     = regexp.MustCompile(`(?s:/\*.*?\*/)|//[^\n]*`)
	headerDirective = regexp.MustCompile(`#[\t\x0b\f ]*(version|extension|include|line)\b`)
)

type unsupportedDirectiveError struct {
	name string
	line int
}

func (e unsupportedDirectiveError) Error() string {
	return fmt.Sprintf("#%s is not supported in a portable fragment", e.name)
}

func (e unsupportedDirectiveError) Unwrap() error { return errThemeCheck }

// Assemble wraps one straight-RGBA render(Shape) function in the v1 contract.
func Assemble(target Target, source []byte) ([]byte, error) {
	if len(source) > maxSourceBytes {
		return nil, fmt.Errorf("%w: theme source exceeds %d bytes", errThemeCheck, maxSourceBytes)
	}
	if !utf8.Valid(source) || bytes.IndexByte(source, 0) >= 0 {
		return nil, fmt.Errorf("%w: theme source must be UTF-8 GLSL without NUL bytes", errThemeCheck)
	}
	source = bytes.ReplaceAll(bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n")), []byte("\r"), []byte("\n"))
	// Look at preprocessing tokens, not comment text. A theme cannot ask a
	// compiler to open another file or override source locations.
	scrubbed := glslComment.ReplaceAllFunc(lineSplice.ReplaceAll(source, nil), func(comment []byte) []byte {
		return bytes.Repeat([]byte(" "), len(comment))
	})
	if directive := headerDirective.FindSubmatchIndex(scrubbed); directive != nil {
		// Blanked comments keep their offsets. Restore splices before the '#'.
		start := directive[0]
		for _, splice := range lineSplice.FindAllIndex(source, -1) {
			if splice[0] > start {
				break
			}
			start += splice[1] - splice[0]
		}
		return nil, unsupportedDirectiveError{
			name: string(scrubbed[directive[2]:directive[3]]),
			line: 1 + bytes.Count(source[:start], []byte("\n")),
		}
	}

	header := "#version 440\n#line 1 0\n"
	switch target {
	case QSB:
	case MSL:
		header += "#define CANTRIP_METAL 1\n"
	default:
		return nil, fmt.Errorf("unknown theme compiler target %q", target)
	}
	// Define main before any theme-local macros can affect its tokens.
	return bytes.Join([][]byte{[]byte(header), []byte(v1Uniforms), []byte(v1Prelude),
		[]byte("vec4 render(Shape s);\n#line 1 2\n"), []byte(v1Footer), []byte("#line 1 1\n"), source, []byte("\n")}, nil), nil
}
