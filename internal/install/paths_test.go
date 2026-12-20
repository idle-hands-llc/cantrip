package install

import (
	"os"
	"path/filepath"
	"testing"
)

// A hotkey written from a dangling link runs a missing binary until setup repairs the link.
func TestBindingCLIUsesTheLinkOnlyWhileItsBinaryExists(t *testing.T) {
	dir := t.TempDir()
	installed := filepath.Join(dir, "installed-cantrip")
	p := Paths{CLI: filepath.Join(dir, "running-cantrip"), CLILink: filepath.Join(dir, "cli")}
	if got := p.BindingCLI(); got != p.CLI {
		t.Fatalf("without a link: %s, want %s", got, p.CLI)
	}
	if err := os.Symlink(installed, p.CLILink); err != nil {
		t.Fatal(err)
	}
	if got := p.BindingCLI(); got != p.CLI {
		t.Fatalf("with a dangling link: %s, want %s", got, p.CLI)
	}
	if err := os.WriteFile(installed, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := p.BindingCLI(); got != p.CLILink {
		t.Fatalf("with a live link: %s, want %s", got, p.CLILink)
	}
}
