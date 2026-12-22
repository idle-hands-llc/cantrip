package hypr

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// BindingState identifies the generated description and the configured chord
// in the default submap. The dispatcher differs across Hyprland versions.
func BindingState(hotkey string) (string, error) {
	state, _, err := bindingState(hotkey)
	return state, err
}

// The second result reports whether any generated toggle remains in the default submap.
func bindingState(hotkey string) (string, bool, error) {
	hotkey = strings.TrimSpace(hotkey)
	disabled := hotkey == "" || strings.EqualFold(hotkey, "none")
	parts := strings.Split(strings.ToUpper(hotkey), "+")
	key := strings.TrimSpace(parts[len(parts)-1])
	mods := map[string]int{
		"SHIFT": 1, "CAPS": 2, "CTRL": 4, "CONTROL": 4, "ALT": 8, "MOD1": 8,
		"MOD2": 16, "MOD3": 32, "SUPER": 64, "WIN": 64, "LOGO": 64, "META": 64, "MOD4": 64, "MOD5": 128,
	}
	mask := 0
	for _, part := range parts[:len(parts)-1] {
		part = strings.TrimSpace(part)
		mod, ok := mods[part]
		if !ok {
			return "", false, fmt.Errorf("unknown Hyprland modifier %q; check the hotkey in config.toml", part)
		}
		mask |= mod
	}

	type binding struct {
		Mask        int    `json:"modmask"`
		Key         string `json:"key"`
		KeyCode     int    `json:"keycode"`
		Submap      string `json:"submap"`
		Universal   string `json:"submap_universal"`
		Description string `json:"description"`
	}
	var bindings []binding
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out []byte
	var err error
	if sock := hyprSocketPath(); sock != "" {
		out, err = queryDirect(ctx, sock, "j/binds")
	}
	if len(out) == 0 || err != nil {
		cmd := exec.CommandContext(ctx, "hyprctl", "-j", "binds")
		cmd.WaitDelay = 100 * time.Millisecond
		out, err = cmd.Output()
	}
	if err != nil || json.Unmarshal(out, &bindings) != nil || bindings == nil {
		return "", false, fmt.Errorf("cannot verify the Cantrip chord with hyprctl -j binds; check the active Hyprland session")
	}
	state, generated := "missing", false
	for _, b := range bindings {
		if b.Submap != "" && b.Universal != "true" {
			continue
		}
		cantrip := b.Description == "Cantrip (toggle)"
		generated = generated || cantrip
		// Hyprland 0.56.2 reports Lua code:N binds without a key or keycode, so only ours can be told apart.
		unnamed := cantrip && b.Key == "" && b.KeyCode == 0 && strings.HasPrefix(key, "CODE:")
		if disabled || b.Mask != mask || !(unnamed || strings.EqualFold(b.Key, key) || fmt.Sprintf("CODE:%d", b.KeyCode) == key) {
			continue
		}
		if state != "missing" || !cantrip {
			state = "conflict"
		} else {
			state = "loaded"
		}
	}
	if disabled {
		state = "disabled"
		if generated {
			state = "still-loaded"
		}
	}
	return state, generated, nil
}
