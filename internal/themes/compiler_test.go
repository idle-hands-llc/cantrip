package themes

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompileQSB(t *testing.T) {
	t.Setenv("CANTRIP_QSB", testTool(t, `
[ "$#" = 9 ] && [ "$1" = --glsl ] && [ "$2" = '100 es,120,150' ] &&
[ "$3" = --hlsl ] && [ "$4" = 50 ] && [ "$5" = --msl ] && [ "$6" = 12 ] &&
[ "$7" = -o ] && [ -f "$9" ] || exit 1
printf 'test artifact' > "$8"
`))
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	artifact, err := Compile(context.Background(), QSB, "local theme.frag", []byte("vec4 render(Shape s) { return vec4(1); }"))
	if err != nil || string(artifact) != "test artifact" {
		t.Fatalf("Compile = %q, %v", artifact, err)
	}
	assertEmptyDir(t, tmp)
}

func TestCompileFailureAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, tool, want string
		deadline         bool
	}{
		{"source diagnostics", `printf "Shader baking failed: ERROR: 1:9: 'typo'\nERROR: 0:5: prelude\nERROR: 2:4: footer\n" >&2; exit 1`, "my theme.frag:9:", false},
		{"large diagnostics", `yes diagnostic | head -c 50000 >&2; exit 1`, "truncated", false},
		{"oversize artifact", `dd if=/dev/null of="$8" bs=1 seek=5000000`, "exceeds", false},
		{"deadline", `exec sleep 30`, "deadline", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CANTRIP_QSB", testTool(t, tc.tool))
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			ctx := context.Background()
			if tc.deadline {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 200*time.Millisecond)
				defer cancel()
			}
			artifact, err := Compile(ctx, QSB, "my theme.frag", []byte("vec4 render(Shape s) { return vec4(1); }"))
			if artifact != nil || err == nil || !strings.Contains(err.Error(), tc.want) || len(err.Error()) > 20000 {
				t.Fatalf("Compile = %d bytes, %v (want %q)", len(artifact), err, tc.want)
			}
			if tc.name == "source diagnostics" {
				for _, loc := range []string{"wrapper prelude:5:", "wrapper footer:4:"} {
					if !strings.Contains(err.Error(), loc) {
						t.Fatal(err)
					}
				}
			}
			if tc.deadline && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			assertEmptyDir(t, tmp)
		})
	}
}

func TestCompileQSBWithoutDetailsSuggestsCheckingCalledFunctions(t *testing.T) {
	t.Setenv("CANTRIP_QSB", testTool(t, `echo 'Shader baking failed:' >&2; exit 1`))
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	source := []byte("vec4 helper();\nvec4 render(Shape s) { return helper(); }")
	artifact, err := Compile(context.Background(), QSB, "my theme.frag", source)
	if artifact != nil || err == nil {
		t.Fatalf("Compile = %d bytes, %v; want a compiler error", len(artifact), err)
	}
	for _, want := range []string{"my theme.frag", "vec4 render(Shape s)", "every function"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("Compile = %v; want %q", err, want)
		}
	}
	assertEmptyDir(t, tmp)
}

func TestCompileMissingQSB(t *testing.T) {
	t.Setenv("CANTRIP_QSB", filepath.Join(t.TempDir(), "no-qsb"))
	_, err := Compile(context.Background(), QSB, "theme.frag", []byte("vec4 render(Shape s) { return vec4(1); }"))
	if err == nil || !strings.Contains(err.Error(), "CANTRIP_QSB") || !strings.Contains(err.Error(), "Qt 6") {
		t.Fatalf("Compile = %v", err)
	}
}

func TestAssembleRejectsUnsupportedHeaders(t *testing.T) {
	for _, source := range []string{
		"#version 440\n", "# /*comment\n*/ include \"hidden\"\n", "// comment\r#inc\\\r\nlude \"hidden\"\n",
		"#extension GL_GOOGLE_include_directive : require\n", "#line 90 2\n",
		strings.Repeat(" ", 1<<20), "\x00", "\xff",
	} {
		if _, err := Assemble(QSB, []byte(source)); err == nil {
			t.Fatalf("Assemble accepted unsupported source (size %d)", len(source))
		}
	}
	if _, err := Assemble(QSB, []byte("// #include is not a directive here\nvec4 render(Shape s) { return vec4(1); }")); err != nil {
		t.Fatal(err)
	}
}

func TestCompileUnsupportedDirectiveLocation(t *testing.T) {
	t.Setenv("CANTRIP_QSB", filepath.Join(t.TempDir(), "no-qsb"))
	for _, tc := range []struct{ name, source, location, directive string }{
		{"preceding multiline comment and split name", "/* preceding\r\nmultiline\r\ncomment */\r\n#inc\\\r\nlude \"hidden\"\r\n", "theme.frag:4:", "#include"},
		{"continued line comment", "// hidden \\\n#version 440\n#\\\nline 90 2\n", "theme.frag:3:", "#line"},
		{"splice before hash and comment after it", "\\\n# /* inline\ncomment */ extension GL_GOOGLE_include_directive : require\n", "theme.frag:2:", "#extension"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile(context.Background(), QSB, filepath.Join("themes", "theme.frag"), []byte(tc.source))
			if err == nil || !strings.HasPrefix(err.Error(), tc.location) || !strings.Contains(err.Error(), tc.directive) {
				t.Fatalf("Compile = %v; want %q and %q", err, tc.location, tc.directive)
			}
		})
	}
}

// Optional real-tool gate; export fixtures for the two native pixel proofs.
func TestCompilePortableFixtures(t *testing.T) {
	out := os.Getenv("CANTRIP_THEME_PROOF_DIR")
	if out == "" {
		t.Skip("set CANTRIP_THEME_PROOF_DIR to an existing scratch directory to run optional real compilers")
	}
	target := NativeTarget()
	for _, name := range []string{"portable-pixels.frag", "portable-guide.frag"} {
		src, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		artifact, err := Compile(context.Background(), target, name, src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, name+"."+string(target)), artifact, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("theme-local macro", func(t *testing.T) {
		src := []byte("#define c 0.5\nvec4 render(Shape s) { return vec4(c); }")
		if _, err := Compile(context.Background(), target, "macro.frag", src); err != nil {
			t.Fatal(err)
		}
	})
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"// line 1\nvec4 render(Shape s) {\n    return noSuchColor;\n}", []string{"example.frag:3:"}},
		{"vec4 notRender(Shape s) { return vec4(0); }", []string{"example.frag", "vec4 render(Shape s)"}},
	} {
		_, err := Compile(context.Background(), target, "example.frag", []byte(tc.source))
		for _, want := range tc.want {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Compile = %v; want %q", err, want)
			}
		}
		t.Log(err)
	}
	t.Run("footer location", func(t *testing.T) {
		wrapped, name, err := assembleNamed(target, "example.frag", []byte("vec4 render(Shape s) { return vec4(1); }"))
		if err != nil {
			t.Fatal(err)
		}
		// Break the first physical line of the footer, not any of the wrapper directives.
		wrapped = bytes.Replace(wrapped, []byte(v1Footer), []byte("brokenFooterToken "+v1Footer), 1)
		steps, err := compilerSteps(target)
		if err != nil {
			t.Fatal(err)
		}
		_, err = compileWrapped(context.Background(), steps, name, wrapped)
		if err == nil || !strings.Contains(err.Error(), "v1 wrapper footer:1:") {
			t.Fatalf("Compile = %v; want a diagnostic on line 1 of v1-footer.glsl", err)
		}
	})
}

func TestUndefinedHelperIsAThemeRejection(t *testing.T) {
	tool := testTool(t, `printf 'ERROR: Linking fragment stage: No function definition (body) found: \n    helper(f1;\n'; exit 3`)
	if err := runCompiler(t.Context(), t.TempDir(), tool, "probe.frag"); !errors.Is(err, errThemeCheck) || !strings.Contains(err.Error(), "helper(") {
		t.Fatalf("undefined helper: %v", err)
	}
}

func testTool(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test compiler")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertEmptyDir(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary files not removed: %v, %v", entries, err)
	}
}
