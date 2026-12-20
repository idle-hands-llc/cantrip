package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPathsResolvesAppBundleFromCLISymlink(t *testing.T) {
	home, err := filepath.EvalSymlinks(shortPrivateTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(home, "Moved Cantrip.app")
	cli := filepath.Join(app, "Contents/MacOS/cantrip")
	bin, err := os.ReadFile(buildTestBin(t))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, cli, string(bin), 0o755)
	entry := filepath.Join(home, "cantrip")
	if err := os.Symlink(cli, entry); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(entry, "paths", "--json")
	cmd.Env = []string{"HOME=" + home, "XDG_RUNTIME_DIR=" + home}
	out, err := cmd.CombinedOutput()
	var paths map[string]string
	if err != nil || json.Unmarshal(out, &paths) != nil || paths["cli_path"] != cli || paths["app_bundle"] != app ||
		paths["license_dir"] != filepath.Join(app, "Contents/Resources") {
		t.Fatalf("bundle paths: %v\n%s", err, out)
	}
}
