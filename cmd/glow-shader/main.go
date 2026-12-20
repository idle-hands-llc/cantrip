// Command glow-shader builds the packaged Linux overlay's shader.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/idle-hands-llc/cantrip/internal/themes"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: glow-shader <output.qsb>")
		os.Exit(2)
	}
	if err := build(os.Args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "glow-shader: %v\n", err)
		os.Exit(1)
	}
}

func build(output string) error {
	artifact, err := themes.CompileBuiltinQSB(context.Background())
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(output), ".edge-glow-*.qsb")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(artifact)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), output)
}
