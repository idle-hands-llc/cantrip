package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

type commandRequest struct {
	Command string           `json:"command"`
	Dev     *ThemeDevRequest `json:"dev,omitempty"`
}

// ThemeDevRequest starts one connection-owned preview. Roots are compared for
// equality only; the daemon always reads from its own source and cache roots.
type ThemeDevRequest struct {
	Style  string     `json:"style"`
	Target string     `json:"target,omitempty"`
	Sim    bool       `json:"sim,omitempty"`
	Roots  ThemeRoots `json:"roots"`
}

type ThemeDevEvent struct {
	Style        string `json:"style"`
	Error        string `json:"theme_error,omitempty"`
	Terminal     bool   `json:"terminal,omitempty"`
	CaptureError string `json:"capture_error,omitempty"`
}

var ErrThemeRootMismatch = errors.New("incompatible theme roots: compare `cantrip paths --json` with the daemon launch environment")

func (d *Daemon) serveThemeDev(conn net.Conn, reader *bufio.Reader, req *ThemeDevRequest) {
	enc := json.NewEncoder(conn)
	reply := func(v any) error {
		_ = conn.SetWriteDeadline(time.Now().Add(commandTimeout))
		return enc.Encode(v)
	}
	if req == nil {
		_ = reply(Response{Error: "missing theme dev request"})
		return
	}
	if req.Roots != d.themeRoots() {
		_ = reply(Response{Error: ErrThemeRootMismatch.Error()})
		return
	}
	if _, ok := themes.CustomSlug(req.Style); !ok || (req.Target != "" && !slices.Contains(config.GlowTargets, req.Target)) {
		_ = reply(Response{Error: "invalid development style or target"})
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	lease := &previewLease{ctx: ctx, cancel: cancel, sim: req.Sim, events: make(chan ThemeDevEvent, 1)}
	defer cancel()
	defer d.stopPreview(lease)
	_ = conn.SetReadDeadline(time.Time{})
	go func() {
		// Any further input (including EOF) ends the lease. We also watch while
		// opening capture so a client that never gets a reply cannot orphan it.
		_, _ = reader.ReadByte()
		cancel()
		d.stopPreview(lease)
	}()
	if d.overlayProbeFn == nil {
		_ = reply(Response{Error: "theme dev requires a running overlay"})
		return
	}
	if err := d.overlayProbeFn(ctx); err != nil {
		_ = reply(Response{Error: fmt.Sprintf("theme dev requires a running overlay: %v", err)})
		return
	}
	res := d.startPreview(lease, req.Style, req.Target)
	if res.OK {
		d.mu.Lock()
		if d.phase == "stopped" {
			d.mu.Unlock()
			_ = reply(Response{Error: "daemon is stopping"})
			return
		}
		d.themeDevReplies.Add(1)
		d.mu.Unlock()
		defer d.themeDevReplies.Done()
	}
	if err := reply(res); err != nil || !res.OK {
		return
	}
	for {
		select {
		case <-ctx.Done():
			d.mu.Lock()
			captureError := lease.captureError
			d.mu.Unlock()
			_ = reply(ThemeDevEvent{Style: req.Style, Terminal: true, CaptureError: captureError})
			return
		case event := <-lease.events:
			if err := reply(event); err != nil {
				return
			}
		}
	}
}

// RunThemeDev holds a dedicated socket for the preview lifetime. The one-shot
// RPC deadline does not apply; canceling ctx closes the connection (Ctrl-C).
func RunThemeDev(ctx context.Context, sockPath string, req ThemeDevRequest, onEvent func(ThemeDevEvent)) error {
	conn, err := dialDaemon(ctx, sockPath)
	if err != nil {
		return fmt.Errorf("theme dev requires a running daemon: %w", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetWriteDeadline(time.Now().Add(commandTimeout))
	if err := json.NewEncoder(conn).Encode(commandRequest{Command: "theme_dev", Dev: &req}); err != nil {
		return err
	}
	dec := json.NewDecoder(conn)
	var res Response
	if err := dec.Decode(&res); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if !res.OK {
		if res.Error != "" {
			return errors.New(res.Error)
		}
		if res.Note != "" {
			return errors.New(res.Note)
		}
		return errors.New("development preview did not start")
	}
	for {
		var event ThemeDevEvent
		if err := dec.Decode(&event); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("daemon disconnected before the development preview ended: %w", err)
			}
			return err
		}
		if event.Terminal {
			if event.CaptureError != "" {
				return errors.New(event.CaptureError)
			}
			return nil
		}
		onEvent(event)
	}
}
