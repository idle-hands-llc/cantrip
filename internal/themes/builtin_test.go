package themes_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

func TestBuiltinSources(t *testing.T) {
	for _, id := range config.GlowStyles {
		t.Run(id, func(t *testing.T) {
			source, err := themes.BuiltinSource(id)
			if err != nil || len(source) == 0 {
				t.Fatalf("BuiltinSource(%q) = %d bytes, %v", id, len(source), err)
			}
			for _, target := range []themes.Target{themes.QSB, themes.MSL} {
				if _, err := themes.Assemble(target, source); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	if _, err := themes.BuiltinSource("../v1-footer"); err == nil {
		t.Fatal("accepted a path instead of a built-in ID")
	}
}

func TestCompileBuiltinForks(t *testing.T) {
	out := os.Getenv("CANTRIP_THEME_PROOF_DIR")
	if out == "" {
		t.Skip("set CANTRIP_THEME_PROOF_DIR to an existing scratch directory to run optional real compilers")
	}
	target := themes.NativeTarget()
	for _, id := range config.GlowStyles {
		t.Run(id, func(t *testing.T) {
			source, err := themes.BuiltinSource(id)
			if err != nil {
				t.Fatal(err)
			}
			name := id + ".frag"
			artifact, err := themes.Compile(context.Background(), target, name, source)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, name+"."+string(target)), artifact, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}
