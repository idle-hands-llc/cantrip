package themes

import (
	"context"
	"embed"
	"fmt"
	"strings"
)

//go:embed builtin/*.frag
var builtins embed.FS

// Indices are the Linux ShaderEffect's u_style values, not catalog order.
var renderOrder = [...]string{
	"horizon", "tally", "viewfinder", "console", "scope", "northern", "tide", "sparks",
	"orbit", "prism", "opal", "notch", "lissajous", "orb", "spectra", "halftone", "tesla",
}

// BuiltinSource returns the same artwork used to build the Qt shader package.
func BuiltinSource(id string) ([]byte, error) {
	if !ValidSlug(id) {
		return nil, fmt.Errorf("unknown built-in theme %q", id)
	}
	source, err := builtins.ReadFile("builtin/" + id + ".frag")
	if err != nil {
		return nil, fmt.Errorf("unknown built-in theme %q", id)
	}
	return source, nil
}

// CompileBuiltinQSB packages every built-in behind the existing Qt entry point.
func CompileBuiltinQSB(ctx context.Context) ([]byte, error) {
	var source strings.Builder
	var dispatch strings.Builder
	source.WriteString("#version 440\n" + v1Uniforms + v1Prelude)
	dispatch.WriteString("vec4 render(Shape s) {\n    int style = int(floor(u_style + 0.5));\n")
	for i, id := range renderOrder {
		art, err := BuiltinSource(id)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&source, "\n#define render render_%s\n%s\n#undef render\n", id, art)
		if i == 0 {
			fmt.Fprintf(&dispatch, "    if (style < 1) return render_%s(s);\n", id)
		} else if i == len(renderOrder)-1 {
			fmt.Fprintf(&dispatch, "    return render_%s(s);\n}\n", id)
		} else {
			fmt.Fprintf(&dispatch, "    if (style == %d) return render_%s(s);\n", i, id)
		}
	}
	source.WriteString(dispatch.String())
	source.WriteString(v1Footer)
	steps, err := compilerSteps(QSB)
	if err != nil {
		return nil, err
	}
	return compileWrapped(ctx, steps, "", []byte(source.String()))
}
