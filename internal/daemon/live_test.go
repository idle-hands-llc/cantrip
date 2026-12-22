package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/overlay"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func waitForState(t *testing.T, d *Daemon, what string, ok func(StateSnapshot) bool) StateSnapshot {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		state := d.HandleCommand("status").State
		if state != nil && ok(*state) {
			return *state
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: %+v", what, state)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSavedConfigEditsApplyWithoutReloadCommand(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	save := func(body string) {
		t.Helper()
		if err := os.WriteFile(d.configPath, []byte(body+testASRDisabledTOML), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save("hotkey = 'CTRL + SPACE'\nglow_style = 'scope'\n")
	cfg, err := config.Load(d.configPath)
	if err != nil {
		t.Fatal(err)
	}
	d.cfg, d.configStamp, d.startHotkey = cfg, statFile(d.configPath), cfg.Hotkey
	notices, bound := make(chan string, 4), make(chan string, 4)
	d.notifyFn = func(_, body string) { notices <- body }
	var refuse atomic.Bool
	d.syncBindingFn = func(hotkey string) error {
		bound <- hotkey
		if refuse.Load() {
			return errors.New("shortcut taken")
		}
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	save("hotkey = 'CTRL + ALT + SPACE'\nglow_style = 'notch'\n") // Saved while the daemon starts.
	go d.watchConfig(ctx, 5*time.Millisecond)
	waitForState(t, d, "the saved style", func(s StateSnapshot) bool { return s.GlowStyle == "notch" })
	if hotkey := receive(t, bound); hotkey != "CTRL + ALT + SPACE" {
		t.Fatalf("bound %q after a hotkey edit", hotkey)
	}

	save("glow_style = \n")
	if notice := receive(t, notices); !strings.Contains(notice, "invalid config") {
		t.Fatalf("an invalid edit notified %q", notice)
	}
	state := waitForState(t, d, "the config error", func(s StateSnapshot) bool { return s.LastError != "" })
	if state.GlowStyle != "notch" {
		t.Fatalf("an invalid edit replaced the running style: %+v", state)
	}
	time.Sleep(50 * time.Millisecond)
	if len(notices) != 0 {
		t.Fatalf("one invalid save notified more than once: %q", <-notices)
	}

	save("hotkey = 'CTRL + ALT + SPACE'\nglow_style = 'orbit'\n")
	waitForState(t, d, "the fixed config", func(s StateSnapshot) bool { return s.GlowStyle == "orbit" && s.LastError == "" })
	if len(bound) != 0 {
		t.Fatalf("rebound an unchanged hotkey: %q", <-bound)
	}

	refuse.Store(true)
	save("hotkey = 'CTRL + SHIFT + SPACE'\nglow_style = 'orbit'\n")
	receive(t, bound)
	if notice := receive(t, notices); !strings.Contains(notice, "not active") {
		t.Fatalf("a refused hotkey notified %q", notice)
	}
	refuse.Store(false)
	save("hotkey = 'CTRL + ALT + SPACE'\nglow_style = 'orbit'\n") // Back to the earlier shortcut.
	if hotkey := receive(t, bound); hotkey != "CTRL + ALT + SPACE" {
		t.Fatalf("the save after a refused hotkey bound %q", hotkey)
	}
}

func TestConfigEditPublishesBindingFailureAndRecovery(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	dir := t.TempDir()
	d.configPath, d.statePath = filepath.Join(dir, "config.toml"), filepath.Join(dir, "state.json")
	const hotkey = "CTRL + RETURN"
	if err := os.WriteFile(d.configPath, []byte("hotkey = '"+hotkey+"'\n"+testASRDisabledTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	d.notifyFn = func(string, string) {}
	d.syncBindingFn = func(string) error { return errors.New("shortcut taken") }
	readState := func() StateSnapshot {
		t.Helper()
		var state StateSnapshot
		data, err := os.ReadFile(d.statePath)
		if err != nil || json.Unmarshal(data, &state) != nil {
			t.Fatalf("read state: %v, %s", err, data)
		}
		return state
	}
	bound := d.applyConfigEdit("CTRL + SPACE")
	if bound != "" || !strings.Contains(readState().LastError, "shortcut taken") {
		t.Fatal("binding failure was not published to state.json")
	}
	d.syncBindingFn = func(string) error { return nil }
	if d.applyConfigEdit(bound) != hotkey || readState().LastError != "" {
		t.Fatal("binding recovery was not published to state.json")
	}
}

func TestConfigEditRestoresHotkeyChangedByTheCLI(t *testing.T) {
	d := themeTestDaemon(t, &stubOverlay{})
	d.configPath = filepath.Join(t.TempDir(), "config.toml")
	save := func(hotkey string) {
		t.Helper()
		if err := os.WriteFile(d.configPath, []byte("hotkey = '"+hotkey+"'\n"+testASRDisabledTOML), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var active string
	d.syncBindingFn = func(hotkey string) error { active = hotkey; return nil }
	save("CTRL + SPACE")
	d.HandleCommand("reload")
	bound := "CTRL + SPACE"

	save("CTRL + RETURN") // The CLI saves, binds and reloads before the watcher looks.
	active = "CTRL + RETURN"
	d.HandleCommand("reload")
	save("CTRL + SPACE") // An editor puts the old shortcut back.
	if bound = d.applyConfigEdit(bound); active != "CTRL + SPACE" || bound != active {
		t.Fatalf("config has CTRL + SPACE, active %q, bound %q", active, bound)
	}
	active = ""
	if d.applyConfigEdit(bound); active != "" {
		t.Fatalf("an unchanged shortcut was bound again: %q", active)
	}
}

func TestDictationGlowFollowsTheFocusedWindow(t *testing.T) {
	ov := &stubOverlay{}
	d := themeTestDaemon(t, ov)
	reader, writer := io.Pipe()
	defer writer.Close()
	d.startCaptureFn = func(int) (audio.CaptureStream, error) { return pipeCaptureStream{reader}, nil }
	d.cfg.GlowTarget = "window"
	d.targetInterval = 5 * time.Millisecond
	var mu sync.Mutex
	focused := platform.Target{Monitor: "main", Rect: []float64{10, 10, 400, 300}}
	setFocus := func(target platform.Target) {
		mu.Lock()
		focused = target
		mu.Unlock()
	}
	d.currentTargetFn = func(mode string) platform.Target {
		if mode == "monitor" {
			return platform.Target{Monitor: "monitor"}
		}
		mu.Lock()
		defer mu.Unlock()
		return focused
	}
	if res := d.Start(); !res.OK {
		t.Fatalf("start: %+v", res)
	}
	defer d.Cancel()
	waitForFrame := func(what string, ok func(overlay.Message) bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			ov.mu.Lock()
			found := slices.ContainsFunc(ov.events, ok)
			ov.mu.Unlock()
			if found {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("no overlay frame %s", what)
	}
	moved := []float64{200, 150, 400, 300}
	setFocus(platform.Target{Monitor: "main", Rect: moved})
	waitForFrame("at the moved window", func(m overlay.Message) bool { return m.State == "listening" && slices.Equal(m.Rect, moved) })

	setFocus(platform.Target{Monitor: "main"}) // The window lookup fails.
	time.Sleep(30 * time.Millisecond)
	setFocus(platform.Target{Monitor: "side", Rect: []float64{0, 0, 800, 600}})
	waitForFrame("on the newly focused window", func(m overlay.Message) bool { return m.State == "listening" && m.Monitor == "side" })
	ov.mu.Lock()
	i := slices.IndexFunc(ov.events, func(m overlay.Message) bool { return m.State == "listening" && m.Rect == nil })
	var flashed overlay.Message
	if i >= 0 {
		flashed = ov.events[i]
	}
	ov.mu.Unlock()
	if i >= 0 {
		t.Fatalf("a failed window lookup moved the glow to the whole monitor: %+v", flashed)
	}

	d.mu.Lock()
	d.cfg.GlowTarget = "monitor" // As a reload during dictation would.
	d.mu.Unlock()
	waitForFrame("on the monitor after glow_target changed", func(m overlay.Message) bool { return m.State == "listening" && m.Monitor == "monitor" })
}
