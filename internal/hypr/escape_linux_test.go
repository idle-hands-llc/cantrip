package hypr

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fakeEscapeIPC(t *testing.T, reply func(dir, cmd string) string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "esc-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "fake")
	sockDir := filepath.Join(dir, "hypr", "fake")
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", filepath.Join(sockDir, ".socket.sock"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { _ = ln.Close(); <-done })
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 4096)
			if n, err := conn.Read(buf); err == nil {
				_, _ = conn.Write([]byte(reply(dir, string(buf[:n]))))
			}
			_ = conn.Close()
		}
	}()
	return dir
}

func TestArmEscapePreflight(t *testing.T) {
	for _, tc := range []struct {
		name, version, binds, hotkey string
		armed                        bool
	}{
		{name: "stop toggle is Escape", version: "0.56.2", binds: `[]`, hotkey: " Escape "},
		{name: "unsupported", version: "0.56.1", binds: `[]`},
		{name: "missing capability", version: "0.56.2", binds: `[{"key":"Space","modmask":4}]`},
		{name: "existing default Escape", version: "0.56.2", binds: `[{"key":"escape","modmask":0,"auto_consuming":false}]`},
		{name: "universal Escape by keycode", version: "0.56.2", binds: `[{"keycode":9,"modmask":0,"submap":"mode","submap_universal":"true","auto_consuming":false}]`},
		{name: "ambiguous default Lua keycode", version: "0.56.2", binds: `[{"key":"","keycode":0,"modmask":0,"submap":"","submap_universal":"false","dispatcher":"__lua","auto_consuming":false}]`},
		{name: "ambiguous universal Lua keycode", version: "0.56.2", binds: `[{"key":"","keycode":0,"modmask":0,"submap":"mode","submap_universal":"true","dispatcher":"__lua","auto_consuming":false}]`},
		{name: "modified and other submap Lua keycodes", version: "0.56.2", binds: `[{"key":"","keycode":0,"modmask":1,"submap":"","submap_universal":"false","dispatcher":"__lua","auto_consuming":false},{"key":"","keycode":0,"modmask":0,"submap":"mode","submap_universal":"false","dispatcher":"__lua","auto_consuming":false}]`, armed: true},
		{name: "modified and other submap Escape", version: "0.56.3", binds: `[{"key":"Escape","modmask":1,"auto_consuming":false},{"key":"Escape","submap":"mode","submap_universal":"false","auto_consuming":false}]`, armed: true},
		{name: "existing Cantrip handle", version: "0.56.2", binds: `[{"key":"Escape","description":"` + escapeDescription + `","dispatcher":"__lua","auto_consuming":true}]`, armed: true},
		{name: "existing Cantrip handle on 0.57", version: "0.57.2", binds: `[{"key":"Escape","description":"` + escapeDescription + `","dispatcher":"function: 0x55d0c3a4b2c0","auto_consuming":true}]`, armed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeEscapeIPC(t, func(_, cmd string) string {
				switch cmd {
				case "j/version":
					return fmt.Sprintf(`{"version":%q}`, tc.version)
				case "j/binds":
					return tc.binds
				default:
					if !tc.armed || !strings.HasPrefix(cmd, "/eval ") {
						t.Errorf("unexpected command: %s", cmd)
					}
					return "ok"
				}
			})
			lease := ArmEscape(dir, tc.hotkey)
			if (lease != nil) != tc.armed {
				t.Fatalf("armed=%v, want %v", lease != nil, tc.armed)
			}
			if lease != nil && lease.Release() {
				t.Fatal("normal release must win unlink")
			}
		})
	}
}

func TestBindingStateAcceptsHyprlandModifierNames(t *testing.T) {
	fakeEscapeIPC(t, func(_, _ string) string {
		return `[{"key":"Space","modmask":64,"description":"Cantrip (toggle)"},{"key":"Return","modmask":8,"description":"Cantrip (toggle)"}]`
	})
	for _, hotkey := range []string{"super+space", "win+space", "logo+space", "meta+space", "mod4+space", "alt+return", "mod1+return"} {
		if state, err := BindingState(hotkey); err != nil || state != "loaded" {
			t.Errorf("%s: %q, %v", hotkey, state, err)
		}
	}
}

func TestBindingStateReadsLuaKeycodesAndUniversalSubmaps(t *testing.T) {
	for _, tc := range []struct{ name, hotkey, binds, want string }{
		{"own Lua keycode", "super+code:61", `[{"key":"","keycode":0,"modmask":64,"description":"Cantrip (toggle)"}]`, "loaded"},
		{"unknown Lua keycode", "super+code:61", `[{"key":"","keycode":0,"modmask":64,"description":""}]`, "missing"},
		{"own keycode with another modifier", "super+code:61", `[{"key":"","keycode":0,"modmask":8,"description":"Cantrip (toggle)"}]`, "missing"},
		{"universal submap conflict", "super+space", `[{"key":"Space","modmask":64,"submap":"mode","submap_universal":"true","description":"other"}]`, "conflict"},
		{"other submap", "super+space", `[{"key":"Space","modmask":64,"submap":"mode","submap_universal":"false","description":"other"}]`, "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeEscapeIPC(t, func(_, _ string) string { return tc.binds })
			if state, err := BindingState(tc.hotkey); err != nil || state != tc.want {
				t.Fatalf("%q, %v; want %q", state, err, tc.want)
			}
		})
	}
}

func TestArmEscapeRevokesMarkerOnIPCFailure(t *testing.T) {
	for _, press := range []bool{false, true} {
		t.Run(fmt.Sprintf("keypress_won=%v", press), func(t *testing.T) {
			installAttempted := false // Only the fake IPC goroutine reads or writes this.
			dir := fakeEscapeIPC(t, func(dir, cmd string) string {
				switch {
				case cmd == "j/version":
					return `{"version":"0.56.2"}`
				case cmd == "j/binds":
					return `[]`
				case strings.HasPrefix(cmd, "/eval "):
					markers, err := filepath.Glob(filepath.Join(dir, "cantrip-escape-*", "*"))
					if err != nil {
						t.Error(err)
						return "error"
					}
					if !installAttempted {
						installAttempted = true
						if len(markers) != 1 {
							t.Errorf("install IPC has %d live markers, want 1", len(markers))
						} else if press {
							if err := os.Remove(markers[0]); err != nil {
								t.Error(err)
							}
						}
						return "" // No install reply, including when the callback already ran.
					}
					if len(markers) != 0 {
						t.Error("release IPC before revoking marker")
					}
					return "error"
				default:
					t.Errorf("unexpected command: %s", cmd)
					return "error"
				}
			})
			lease := ArmEscape(dir, "CTRL + SPACE")
			if press && (lease == nil || !lease.Canceled() || !lease.Release()) || !press && lease != nil {
				t.Fatalf("unexpected lease after lost install reply: %+v", lease)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "hypr" {
				t.Fatalf("install failure left lease files: %v, %v", entries, err)
			}
		})
	}
}

func TestEscapeLeaseReleaseDoesNotCancelOnUnlinkPermissionError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can unlink markers in a read-only directory")
	}
	dir := fakeEscapeIPC(t, func(_, cmd string) string {
		switch {
		case cmd == "j/version":
			return `{"version":"0.56.2"}`
		case cmd == "j/binds":
			return `[]`
		case strings.HasPrefix(cmd, "/eval "):
			return "ok"
		default:
			t.Errorf("unexpected command: %s", cmd)
			return "error"
		}
	})
	lease := ArmEscape(dir, "CTRL + SPACE")
	if lease == nil {
		t.Fatal("could not arm Escape")
	}
	t.Cleanup(func() { lease.Release() })
	markers, err := filepath.Glob(filepath.Join(dir, "cantrip-escape-*", "*"))
	if err != nil || len(markers) != 1 {
		t.Fatalf("expected one live marker: %v, %v", markers, err)
	}
	leaseDir := filepath.Dir(markers[0])
	if err := os.Chmod(leaseDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(leaseDir, 0o700); err != nil {
			t.Error(err)
		}
	})
	canceled := lease.Release()
	if _, err := os.Stat(markers[0]); err != nil {
		t.Fatalf("expected marker to survive failed unlink: %v", err)
	}
	if canceled {
		t.Fatal("Release reported an Escape cancel after failing to unlink a live marker")
	}
}

func TestEscapeMarkerRequiresLiveDirectoryFD(t *testing.T) {
	dir := fakeEscapeIPC(t, func(_, _ string) string { return "" })
	lease := newEscapeLease("", dir)
	if lease == nil {
		t.Fatal("could not create lease")
	}
	marker := filepath.Join(lease.dirPath, filepath.Base(lease.marker))
	t.Cleanup(func() {
		_ = os.Remove(marker)
		_ = os.Remove(lease.dirPath)
		_ = lease.runtimeDir.Close()
	})
	// Model a daemon losing the handle without getting to unlink its marker.
	if err := lease.dir.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected marker to survive on disk: %v", err)
	}
	if err := os.Remove(lease.marker); err == nil {
		t.Fatal("compositor path could still unlink the marker after fd closure")
	}
}

func TestEscapeLuaRouting(t *testing.T) {
	lua, err := exec.LookPath("lua")
	if err != nil {
		t.Skip("lua interpreter unavailable for synthetic key routing")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "fake")
	lease := func() *EscapeLease {
		l := newEscapeLease(filepath.Join(dir, "missing.sock"), dir)
		if l == nil {
			t.Fatal("could not create lease")
		}
		t.Cleanup(func() { l.Release() })
		return l
	}
	first, second, third, fourth := lease(), lease(), lease(), lease()
	if lease := ArmEscape(dir, "CTRL + SPACE"); lease != nil {
		t.Fatal("armed without a Hyprland socket")
	}
	// Execute the actual emitted Lua with a minimal compositor stub. Route models
	// Hyprland's modifier match and the callback result's auto_consuming behavior.
	script := `local binds = {}
local unsupported = false
hl = {bind = function(key, callback, opts)
    assert(key == "Escape" and opts.auto_consuming)
    local b = {enabled = true, auto_consuming = not unsupported, callback = callback}
    function b:set_enabled(enabled) self.enabled = enabled end
    setmetatable(b, {__tostring = function(h) return h.expired and "HL.Keybind(expired)" or "HL.Keybind" end})
    binds[#binds + 1] = b
    return b
end}
local function route(key, modified)
    local b = binds[#binds]
    if b and b.enabled and key == "Escape" and not modified then
        local success, result = pcall(b.callback)
        return not b.auto_consuming or (success and result.ok)
    end
    return false
end
assert(not route("Escape", false))
` + armEscapeLua(first.marker) + `
assert(not route("Escape", true) and not route("x", false))
assert(route("Escape", false) and not binds[1].enabled)
assert(not route("Escape", false))
` + armEscapeLua(second.marker) + "\n" + releaseEscapeLua(first.marker) + `
assert(#binds == 1 and binds[1].enabled)
` + releaseEscapeLua(second.marker) + `
assert(not binds[1].enabled and not route("Escape", false))
` + armEscapeLua(third.marker) + fmt.Sprintf(`
assert(os.remove(%q)) -- Marker revoked but disarm IPC never got through.
assert(not route("Escape", false) and not binds[1].enabled)
binds[1].expired = true
`, third.marker) + armEscapeLua(fourth.marker) + `
assert(#binds == 2 and not binds[1].callback().ok and route("Escape", false))
unsupported = true
binds[2].expired = true
local ok = pcall(function()
` + armEscapeLua(second.marker) + `
end)
assert(not ok and not binds[3].enabled and not route("Escape", false))
`
	cmd := exec.Command(lua, "-")
	cmd.Dir = dir
	cmd.Env = []string{"PATH="}
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("synthetic Escape routing: %v\n%s", err, out)
	}
	if !first.Canceled() || second.Canceled() || !fourth.Canceled() {
		t.Fatal("expected only matching live Escape callbacks to unlink markers")
	}
}
