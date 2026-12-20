//go:build !linux && !darwin

package paste

import (
	"context"
	"errors"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

func Insert(string, string, platform.Destination) (<-chan error, error) {
	return nil, errors.New("automatic insertion is not supported on this platform")
}

func Copy(context.Context, string) error {
	return errors.New("clipboard copy is not supported on this platform")
}
