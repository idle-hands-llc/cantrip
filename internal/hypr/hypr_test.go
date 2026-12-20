package hypr

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestResolveTarget(t *testing.T) {
	monitors := []Monitor{
		{ID: 0, Name: "DP-1", X: 0, Y: 862, Width: 3440, Height: 1440, Scale: 1, Transform: 0, Focused: true},
		{ID: 1, Name: "DP-2", X: 3440, Y: 0, Width: 2560, Height: 1440, Scale: 1, Transform: 1, Focused: false},
	}

	win := &Window{Address: "0xabc", Monitor: 0, At: []float64{12, 900}, Size: []float64{1758, 1390}}
	got := ResolveTarget(monitors, win, "window", 6, "")
	if got.Monitor != "DP-1" || got.Radius != 6 || !reflect.DeepEqual(got.Rect, []float64{12, 38, 1758, 1390}) {
		t.Fatalf("unexpected DP-1 target: %+v", got)
	}

	winPort := &Window{Address: "0xdef", Monitor: 1, At: []float64{3450, 20}, Size: []float64{1420, 2520}}
	gotPort := ResolveTarget(monitors, winPort, "window", 0, "")
	if gotPort.Monitor != "DP-2" || !reflect.DeepEqual(gotPort.Rect, []float64{10, 20, 1420, 2520}) {
		t.Fatalf("unexpected portrait target: %+v", gotPort)
	}

	gotMon := ResolveTarget(monitors, win, "monitor", 0, "")
	if gotMon.Monitor != "DP-1" || gotMon.Rect != nil {
		t.Fatalf("expected nil rect in monitor mode, got %+v", gotMon)
	}
}

func TestCurrentDestination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Hyprland IPC requires a Unix session")
	}
	// The native Mac temp directory can exceed the Unix socket path limit.
	runtimeDir, err := os.MkdirTemp("/tmp", "cantrip-hypr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runtimeDir) })
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test")
	t.Setenv("PATH", runtimeDir) // Never use a live hyprctl as fallback.
	sockDir := filepath.Join(runtimeDir, "hypr", "test")
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(sockDir, ".socket.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	reply := func(window string) <-chan error {
		if err := listener.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				done <- err
				return
			}
			defer conn.Close()
			var request [len("j/activewindow")]byte
			if _, err := io.ReadFull(conn, request[:]); err != nil {
				done <- err
				return
			}
			if string(request[:]) != "j/activewindow" {
				done <- fmt.Errorf("unexpected IPC request %q", request)
				return
			}
			_, err = io.WriteString(conn, window)
			done <- err
		}()
		return done
	}
	queried := reply(`{"address":"0x123","pid":12,"class":"some-terminal","tags":["terminal*"]}`)
	dest, err := CurrentDestination(t.Context())
	if err != nil || !dest.IsTerminal() {
		t.Fatalf("sampled terminal destination: %v", err)
	}
	if err := <-queried; err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, window, wantErr string }{
		{"geometry and title do not identify window", `{"address":"0x123","pid":12,"class":"some-terminal","tags":["terminal*"],"title":"new title","at":[5,10]}`, ""},
		{"same app different window", `{"address":"0x456","pid":12,"class":"some-terminal","tags":["terminal*"]}`, "focused window changed"},
		{"same address different pid", `{"address":"0x123","pid":23,"class":"some-terminal","tags":["terminal*"]}`, "focused window changed"},
		{"missing pid", `{"address":"0x123","class":"some-terminal"}`, "no reliable focused window"},
		{"missing class", `{"address":"0x123","pid":12}`, "no reliable focused window"},
		{"zero address", `{"address":"0x0","pid":12,"class":"some-terminal"}`, "no reliable focused window"},
		{"broken IPC response", `{`, "could not query the focused window"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			queried := reply(tc.window)
			err := dest.CheckFocused(context.Background())
			if (tc.wantErr == "" && err != nil) || (tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr))) {
				t.Errorf("CheckFocused = %v, want %q", err, tc.wantErr)
			}
			if err := <-queried; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRenderHyprLuaRegistersToggleWithAndWithoutOmarchy(t *testing.T) {
	lua, err := exec.LookPath("lua")
	if err != nil {
		t.Skip("Lua interpreter unavailable; cannot execute generated Lua against fixture APIs")
	}
	const hotkey = "CTRL + SPACE &<> '\"\\ café\u2028\n\t\v\x011"
	const cliBin = "/home/R&D <\"café\"> user's\\bin/\r\n\t\x7fcantrip"
	const command = "'/home/R&D <\"café\"> user'\\''s\\bin/\r\n\t\x7fcantrip' toggle"
	const api = `
local registered, layer = 0, false
local function bind(keys, command, description)
    assert(keys == os.getenv('EXPECTED_HOTKEY') and description == 'Cantrip (toggle)')
    assert(command == os.getenv('EXPECTED_COMMAND'))
    registered = registered + 1
end
hl = {
    layer_rule = function(rule) layer = rule.match.namespace == '^cantrip-overlay$' end,
    dsp = { exec_cmd = function(cmd) return cmd end },
}
`
	for _, tc := range []struct{ name, fixture, hotkey, registered string }{
		{"plain", `hl.bind = function(keys, command, options) bind(keys, command, options.description) end`, "CTRL + SPACE", "1"},
		{"omarchy", `o = {bind = function(keys, description, command) bind(keys, command, description) end}`, hotkey, "1"},
		{"disabled", ``, "none", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(lua, "-")
			cmd.Env = []string{"HOME=" + t.TempDir(), "EXPECTED_HOTKEY=" + tc.hotkey, "EXPECTED_COMMAND=" + command}
			cmd.Stdin = strings.NewReader(api + tc.fixture + "\n" + RenderHyprLua(tc.hotkey, cliBin) + "assert(layer and registered == " + tc.registered + ")\n")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generated binding: %v\n%s", err, out)
			}
		})
	}
}
