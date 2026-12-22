package platform_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func TestSyncBindingWithoutStateDirRefusesBeforeMutation(t *testing.T) {
	root := t.TempDir()
	lua := filepath.Join(root, "config", "generated.lua")
	cli := filepath.Join(root, "bin", "cantrip")
	if changed, err := platform.SyncBinding(lua, "CTRL + SPACE", cli, false); err == nil || changed {
		t.Fatalf("binding sync with no CLI state directory: changed=%v, %v", changed, err)
	}
	if _, err := os.Lstat(filepath.Dir(lua)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refusal changed the filesystem: %v", err)
	}
}
