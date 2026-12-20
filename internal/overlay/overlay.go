package overlay

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/themes"
)

type Message struct {
	State   string    `json:"state"`
	Level   float64   `json:"level"`
	Monitor string    `json:"monitor"`
	Rect    []float64 `json:"rect"`
	Radius  float64   `json:"radius"`
	Style   string    `json:"style"`
	Instant bool      `json:"instant"`
	Bands   []float64 `json:"bands,omitempty"`
	Wave    []float64 `json:"wave,omitempty"`

	// Shader is <slug>.<64 lowercase hex>.<qsb|msl> under the local private cache.
	// A built-in style or an absent/empty shader clears any custom effect.
	Shader      string `json:"shader,omitempty"`
	ShaderCache string `json:"shader_cache,omitempty"` // Store.CacheIdentity, never a path.
	Session     uint64 `json:"session,omitempty"`      // Scoped to the sending daemon, not global.
	Preview     string `json:"preview,omitempty"`      // "picker" or "dev" for active previews.

	artifact *themes.Artifact
}

func (m *Message) SetShader(cacheIdentity string, a *themes.Artifact) {
	if a != nil {
		m.Shader, m.ShaderCache, m.artifact = a.Leaf, cacheIdentity, a
	}
}

type Sender interface {
	Send(msg Message)
}

type Client struct {
	path string
	mu   sync.Mutex
	conn net.Conn
}

func NewClient(sockPath string) *Client {
	return &Client{path: sockPath}
}

func (c *Client) Validate() error {
	return platform.ValidateSocketPath(c.path)
}

// Check probes reachability without sending an overlay frame.
func (c *Client) Check(ctx context.Context) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	return conn.Close()
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 250 * time.Millisecond}
	return dialer.DialContext(ctx, "unix", c.path)
}

func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
	}
}

func (c *Client) Send(msg Message) {
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	payload = append(payload, '\n')

	c.mu.Lock()
	defer c.mu.Unlock()

	for attempt := 0; attempt < 2; attempt++ {
		if c.conn == nil {
			conn, err := c.dial(context.Background())
			if err != nil {
				return
			}
			c.conn = conn
		}
		_ = c.conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
		if _, err := c.conn.Write(payload); err == nil {
			return
		}
		_ = c.conn.Close()
		c.conn = nil
	}
}
