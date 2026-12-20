//go:build darwin

package paste

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"sync"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

var clipMu sync.Mutex

func Copy(ctx context.Context, text string) error {
	_, bounded := ctx.Deadline()
	if bounded {
		if !clipMu.TryLock() {
			return errors.New("clipboard is busy")
		}
	} else {
		clipMu.Lock()
	}
	defer clipMu.Unlock()
	cmd := exec.CommandContext(ctx, "pbcopy")
	if bounded {
		cmd.WaitDelay = 100 * time.Millisecond // Bound a stalled stdin pipe after cancellation.
	}
	cmd.Stdin = bytes.NewBufferString(text)
	return cmd.Run()
}

func Insert(text, _ string, destination platform.Destination) (<-chan error, error) {
	return destination.Paste(text)
}
