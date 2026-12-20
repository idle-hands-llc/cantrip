package hypr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Monitor struct {
	ID        int     `json:"id"`
	Name      string  `json:"name"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Width     float64 `json:"width"`
	Height    float64 `json:"height"`
	Scale     float64 `json:"scale"`
	Transform int     `json:"transform"`
	Focused   bool    `json:"focused"`
}

type Window struct {
	Address string    `json:"address"`
	Class   string    `json:"class"`
	PID     int       `json:"pid"`
	Monitor int       `json:"monitor"`
	At      []float64 `json:"at"`
	Size    []float64 `json:"size"`
	Tags    []string  `json:"tags"`
}

type Workspace struct {
	Monitor string `json:"monitor"`
}

type Target struct {
	Monitor string    `json:"monitor"`
	Rect    []float64 `json:"rect"`
	Radius  float64   `json:"radius"`
}

func LogicalSize(m Monitor) (float64, float64) {
	scale := m.Scale
	if scale <= 0 {
		scale = 1
	}
	w := m.Width / scale
	h := m.Height / scale
	if m.Transform == 1 || m.Transform == 3 || m.Transform == 5 || m.Transform == 7 {
		return h, w
	}
	return w, h
}

func ResolveTarget(monitors []Monitor, win *Window, glowTarget string, rounding int, fallbackMonitor string) Target {
	monByID := make(map[int]Monitor, len(monitors))
	monByName := make(map[string]Monitor, len(monitors))
	for _, m := range monitors {
		monByID[m.ID] = m
		monByName[m.Name] = m
	}

	var mon *Monitor
	hasWin := win != nil && win.Address != ""
	if hasWin {
		if m, ok := monByID[win.Monitor]; ok {
			mon = &m
		}
	}
	if mon == nil && fallbackMonitor != "" {
		if m, ok := monByName[fallbackMonitor]; ok {
			mon = &m
		}
	}
	if mon == nil && len(monitors) > 0 {
		for i := range monitors {
			if monitors[i].Focused {
				mon = &monitors[i]
				break
			}
		}
		if mon == nil {
			mon = &monitors[0]
		}
	}

	r := float64(max(0, rounding))
	monName := fallbackMonitor
	if mon != nil {
		monName = mon.Name
	}
	if glowTarget != "window" || !hasWin || mon == nil || len(win.At) != 2 || len(win.Size) != 2 {
		return Target{Monitor: monName, Rect: nil, Radius: r}
	}
	if win.Size[0] <= 16 || win.Size[1] <= 16 {
		return Target{Monitor: monName, Rect: nil, Radius: r}
	}

	monW, monH := LogicalSize(*mon)
	rx := win.At[0] - mon.X
	ry := win.At[1] - mon.Y
	x1 := clamp(rx, 0, monW)
	y1 := clamp(ry, 0, monH)
	x2 := clamp(rx+win.Size[0], 0, monW)
	y2 := clamp(ry+win.Size[1], 0, monH)
	if (x2-x1) <= 16 || (y2-y1) <= 16 {
		return Target{Monitor: monName, Rect: nil, Radius: r}
	}
	return Target{
		Monitor: monName,
		Rect:    []float64{round1(x1), round1(y1), round1(x2 - x1), round1(y2 - y1)},
		Radius:  r,
	}
}

func hyprSocketPath() string {
	sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if sig == "" {
		return ""
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = "/tmp"
	}
	p := filepath.Join(runtimeDir, "hypr", sig, ".socket.sock")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// queryDirect sends a Hyprland IPC command (e.g. "j/monitors") directly over .socket.sock
// with zero subprocess fork overhead (~0.1ms).
func queryDirect(ctx context.Context, sockPath, cmd string) ([]byte, error) {
	dialer := net.Dialer{Timeout: 300 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(500 * time.Millisecond)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write([]byte(cmd)); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(conn, 2<<20))
}

func queryJSON(v any, args ...string) error {
	if sock := hyprSocketPath(); sock != "" {
		out, err := queryDirect(context.Background(), sock, "j/"+strings.Join(args, " "))
		if err == nil {
			return json.Unmarshal(out, v)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return queryHyprctl(ctx, v, args...)
}

func queryHyprctl(ctx context.Context, v any, args ...string) error {
	full := append(append([]string{}, args...), "-j")
	cmd := exec.CommandContext(ctx, "hyprctl", full...)
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	return json.Unmarshal(out, v)
}

// CurrentTarget queries monitors, activewindow, activeworkspace, and rounding concurrently.
func CurrentTarget(glowTarget string) Target {
	var (
		monitors []Monitor
		win      Window
		winOK    bool
		ws       Workspace
		opt      struct {
			Int int `json:"int"`
		}
		wg sync.WaitGroup
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		_ = queryJSON(&monitors, "monitors")
	}()
	go func() {
		defer wg.Done()
		if err := queryJSON(&win, "activewindow"); err == nil && win.Address != "" {
			winOK = true
		}
	}()
	go func() {
		defer wg.Done()
		_ = queryJSON(&ws, "activeworkspace")
	}()
	go func() {
		defer wg.Done()
		_ = queryJSON(&opt, "getoption", "decoration:rounding")
	}()
	wg.Wait()

	var winPtr *Window
	if winOK {
		winPtr = &win
	}
	return ResolveTarget(monitors, winPtr, glowTarget, opt.Int, ws.Monitor)
}

// Destination identifies one focused window independently of overlay geometry.
// It is valid only for the current delivery attempt and must not be persisted.
type Destination struct {
	address  uint64
	pid      int
	class    string
	terminal bool
}

func CurrentDestination(ctx context.Context) (Destination, error) {
	var win Window
	var err error
	if sock := hyprSocketPath(); sock != "" {
		var out []byte
		if out, err = queryDirect(ctx, sock, "j/activewindow"); err == nil {
			err = json.Unmarshal(out, &win)
		}
	} else {
		err = queryHyprctl(ctx, &win, "activewindow")
	}
	if err != nil || ctx.Err() != nil {
		return Destination{}, errors.New("could not query the focused window from Hyprland")
	}
	hex, ok := strings.CutPrefix(win.Address, "0x")
	address, err := strconv.ParseUint(hex, 16, 64)
	if !ok || err != nil || address == 0 || win.PID <= 0 || strings.TrimSpace(win.Class) == "" {
		return Destination{}, errors.New("no reliable focused window in Hyprland")
	}
	return Destination{address, win.PID, win.Class, win.isTerminal()}, nil
}

func (d Destination) CheckFocused(ctx context.Context) error {
	if d.address == 0 {
		return errors.New("no reliable focused window at Stop")
	}
	current, err := CurrentDestination(ctx)
	if err != nil {
		return err
	}
	if current != d {
		return errors.New("focused window changed after Stop")
	}
	return nil
}

func (d Destination) IsTerminal() bool { return d.terminal }

func (win Window) isTerminal() bool {
	for _, tag := range win.Tags {
		if strings.TrimRight(tag, "*") == "terminal" {
			return true
		}
	}
	switch strings.ToLower(win.Class) {
	case "alacritty", "foot", "kitty", "ghostty", "com.mitchellh.ghostty", "wezterm":
		return true
	}
	return false
}

func RenderHyprLua(hotkey, cliBin string) string {
	lines := []string{
		"-- Managed by cantrip from ~/.config/cantrip/config.toml",
		`hl.layer_rule({ match = { namespace = "^cantrip-overlay$" }, no_anim = true, animation = "none" })`,
	}
	hk := strings.TrimSpace(hotkey)
	if hk != "" && !strings.EqualFold(hk, "none") {
		cmd := "'" + strings.ReplaceAll(cliBin, "'", "'\\''") + "' toggle"
		lines = append(lines, fmt.Sprintf(`local keys, action = %s, %s
local description = "Cantrip (toggle)"
if type(o) == "table" and type(o.bind) == "function" then
    o.bind(keys, description, action)
else
    hl.bind(keys, hl.dsp.exec_cmd(action), { description = description })
end`, quoteLuaString(hk), quoteLuaString(cmd)))
	}
	return strings.Join(lines, "\n") + "\n"
}

func quoteLuaString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < ' ' || c == 0x7f:
			// Lua 5.1 supports decimal byte escapes; three digits delimit a following digit.
			fmt.Fprintf(&b, "\\%03d", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func SyncBinding(hyprLuaPath, hotkey, cliBin string, reload bool) (bool, error) {
	desired := RenderHyprLua(hotkey, cliBin)
	if err := os.MkdirAll(filepath.Dir(hyprLuaPath), 0o700); err != nil {
		return false, err
	}
	if prev, err := os.ReadFile(hyprLuaPath); err == nil && string(prev) == desired {
		return false, nil
	}
	if err := os.WriteFile(hyprLuaPath, []byte(desired), 0o600); err != nil {
		return false, err
	}
	if reload {
		if sock := hyprSocketPath(); sock != "" {
			if _, err := queryDirect(context.Background(), sock, "/reload"); err == nil {
				return true, nil
			}
		}
		_ = exec.Command("hyprctl", "reload").Run()
	}
	return true, nil
}

func clamp(v, lo, hi float64) float64 {
	return math.Max(lo, math.Min(hi, v))
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
