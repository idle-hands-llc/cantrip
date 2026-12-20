package hypr

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const escapeDescription = "Cantrip (dictation Escape)"

// EscapeLease is owned by one listening take. The only way Escape cancels it
// is by winning the unlink of the same marker used by Release.
type EscapeLease struct {
	socket, marker, dirPath string
	dir, runtimeDir         *os.File
	canceled                bool
}

func ArmEscape(runtimeDir, hotkey string) *EscapeLease {
	if isEscapeKey(strings.TrimSpace(hotkey), 0) {
		return nil
	}
	socket := hyprSocketPath()
	if socket == "" || !supportsEscape(socket) {
		return nil
	}
	lease := newEscapeLease(socket, runtimeDir)
	if lease == nil {
		return nil
	}
	if !evalEscape(socket, armEscapeLua(lease.marker)) {
		// A lost reply can mean that Escape already won, not just that eval failed.
		if !lease.Release() {
			return nil
		}
	}
	return lease
}

func (l *EscapeLease) Canceled() bool {
	if l.dir == nil {
		return l.canceled
	}
	_, err := os.Stat(l.marker)
	return os.IsNotExist(err)
}

func (l *EscapeLease) Release() bool {
	if l.dir != nil {
		// Revoke before trying IPC. Even a delayed install/release or a missing
		// socket must not leave an armed marker once listening is over.
		err := os.Remove(l.marker)
		l.canceled = os.IsNotExist(err)
		if err != nil && !l.canceled {
			fmt.Fprintf(os.Stderr, "[cantrip] revoke Escape marker: %v\n", err)
		}
		_ = l.dir.Close()
		l.dir = nil
		_ = os.Remove(l.dirPath)
		_ = l.runtimeDir.Close()
		_ = evalEscape(l.socket, releaseEscapeLua(l.marker))
	}
	return l.canceled
}

func newEscapeLease(socket, runtimeDir string) *EscapeLease {
	flags := os.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW
	root, err := os.OpenFile(runtimeDir, flags, 0)
	if err != nil {
		return nil
	}
	info, err := root.Stat()
	if err != nil || int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() || info.Mode().Perm()&0o077 != 0 {
		_ = root.Close()
		return nil
	}
	procDir := func(f *os.File) string { return fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), f.Fd()) }
	// A dedicated directory also prevents a stale marker from becoming reachable
	// again through the main runtime directory if both PID and fd are recycled.
	dirPath, err := os.MkdirTemp(procDir(root), "cantrip-escape-")
	if err != nil {
		_ = root.Close()
		return nil
	}
	dir, err := os.OpenFile(dirPath, flags, 0)
	if err != nil {
		_ = os.Remove(dirPath)
		_ = root.Close()
		return nil
	}
	marker := procDir(dir) + "/" + rand.Text()
	f, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		_ = dir.Close()
		_ = os.Remove(dirPath)
		_ = root.Close()
		return nil
	}
	_ = f.Close()
	return &EscapeLease{socket: socket, marker: marker, dirPath: dirPath, dir: dir, runtimeDir: root}
}

func supportsEscape(socket string) bool {
	var version struct{ Version string }
	out, err := queryDirect(context.Background(), socket, "j/version")
	if err != nil || json.Unmarshal(out, &version) != nil || !escapeVersionSupported(version.Version) {
		return false
	}
	var binds []struct {
		Key           string
		Keycode       int
		Modmask       int
		Submap        string
		Universal     string `json:"submap_universal"`
		Description   string
		AutoConsuming *bool `json:"auto_consuming"`
	}
	out, err = queryDirect(context.Background(), socket, "j/binds")
	if err != nil || json.Unmarshal(out, &binds) != nil || binds == nil {
		return false
	}
	for _, b := range binds {
		if b.AutoConsuming == nil {
			return false
		}
		if b.Modmask != 0 || (b.Submap != "" && b.Universal != "true") {
			continue
		}
		// Hyprland 0.56.2 reports Lua code:N binds without a key or keycode.
		if b.Key == "" && b.Keycode == 0 {
			return false
		}
		// The description is Cantrip's marker: Hyprland 0.56 reports the Lua handler as __lua
		// and 0.57 as "function: 0x...", so the dispatcher can't identify it.
		if isEscapeKey(b.Key, b.Keycode) && (b.Description != escapeDescription || !*b.AutoConsuming) {
			return false
		}
	}
	return true
}

func escapeVersionSupported(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	var v [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return false
		}
		v[i] = n
	}
	return v[0] > 0 || v[1] > 56 || (v[1] == 56 && v[2] >= 2)
}

func isEscapeKey(key string, code int) bool {
	return code == 9 || strings.EqualFold(key, "Escape") || strings.EqualFold(key, "code:9")
}

func evalEscape(socket, lua string) bool {
	out, err := queryDirect(context.Background(), socket, "/eval "+lua)
	return err == nil && strings.TrimSpace(string(out)) == "ok"
}

func armEscapeLua(marker string) string {
	// Only the numeric proc path and a generated alphanumeric basename enter Lua.
	return fmt.Sprintf(`local marker = %q
assert(type(os.remove) == "function")
assert(io.open(marker, "r")):close()
local slot = __cantrip_dictation_escape
if not slot then
    slot = {}
    __cantrip_dictation_escape = slot
end
if not slot.handle or tostring(slot.handle) == "HL.Keybind(expired)" then
    slot.marker = nil
    local handle
    handle = hl.bind("Escape", function()
        if slot.handle ~= handle then return {ok = false} end
        local current = slot.marker
        slot.marker = nil
        handle:set_enabled(false)
        return {ok = current ~= nil and os.remove(current) == true}
    end, {auto_consuming = true, description = %q})
    handle:set_enabled(false)
    slot.handle = handle
end
assert(slot.handle.auto_consuming == true)
slot.marker = marker
slot.handle:set_enabled(true)
assert(slot.handle.enabled == true)`, marker, escapeDescription)
}

func releaseEscapeLua(marker string) string {
	return fmt.Sprintf(`local marker = %q
local slot = __cantrip_dictation_escape
if slot and slot.marker == marker then
    slot.marker = nil
    if slot.handle and tostring(slot.handle) ~= "HL.Keybind(expired)" then
        slot.handle:set_enabled(false)
    end
end`, marker)
}
