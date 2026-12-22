package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/hypr"
)

func TestLinuxLiveRebindPreservesConflictingLua(t *testing.T) {
	for _, kind := range []string{"personal file", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HOME", root)
			t.Setenv("XDG_STATE_HOME", root)
			t.Setenv("XDG_RUNTIME_DIR", root)
			t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test")
			t.Setenv("CANTRIP_HOTKEY", "")
			t.Setenv("PATH", root)
			if err := os.WriteFile(filepath.Join(root, "hyprctl"), []byte("#!/bin/sh\necho '[]'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			stateDir := filepath.Join(root, "cantrip")
			if err := os.Mkdir(stateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			cfg, lua, target, cli := filepath.Join(root, "config.toml"), filepath.Join(root, "hypr.lua"), filepath.Join(root, "personal.lua"), filepath.Join(stateDir, "cli")
			const personal = "-- personal Lua\n"
			if kind == "symlink" {
				if err := os.WriteFile(target, []byte(personal), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, lua); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(lua, []byte(personal), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(lua, hypr.LuaOwner(stateDir)); err != nil {
				t.Fatal(err)
			}
			d := New(cfg, lua, cli, filepath.Join(root, "state.json"), filepath.Join(root, "daemon.sock"), &stubOverlay{})
			d.notifyFn = func(string, string) {}
			const hotkey = "CTRL + RETURN"
			if err := os.WriteFile(cfg, []byte("hotkey = '"+hotkey+"'\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if bound := d.applyConfigEdit(d.startHotkey); bound != "" {
				t.Fatalf("live rebind reported a refused binding active: %q", bound)
			}
			if state := d.HandleCommand("status").State; state == nil || !strings.Contains(state.LastError, "not active") {
				t.Fatalf("live rebind did not report the binding refusal: %+v", state)
			}
			if got, err := os.ReadFile(lua); err != nil || string(got) != personal {
				t.Fatalf("changed personal Lua: %q, %v", got, err)
			}
			if kind == "symlink" {
				if got, err := os.Readlink(lua); err != nil || got != target {
					t.Fatalf("changed Lua symlink: %q, %v", got, err)
				}
			}
			if err := os.Rename(lua, lua+".saved"); err != nil {
				t.Fatal(err)
			}
			if bound := d.applyConfigEdit(""); bound != hotkey {
				t.Fatalf("retry after moving the conflict: %q", bound)
			}
			binding := hypr.ManagedLua{Path: lua, Owner: hypr.LuaOwner(stateDir), CLI: cli}
			if err := binding.Check(hotkey); err != nil {
				t.Fatal(err)
			}
		})
	}
}
