package setup

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/install"
)

// Dispatch is shared by both platform CLIs. Queries return JSON-ready status;
// setup, removal and restart delegate only their platform effects.
func (s Store) Dispatch(command string, args []string, lifecycle Lifecycle, checkIdle func() error) (*Status, error) {
	if command == "setup" && slices.Equal(args, []string{"--status", "--json"}) {
		st, err := s.Status()
		return &st, err
	}
	if command == "setup" && slices.Equal(args, []string{"--start", "--json"}) {
		st, err := s.Start()
		return &st, err
	}
	if command == "setup" && len(args) == 3 && args[0] == "--record-step" {
		return nil, s.Record(args[1], Outcome(args[2]))
	}
	paths, err := install.Resolve()
	if err != nil {
		return nil, err
	}
	if locking, ok := lifecycle.(interface{ Lock() (io.Closer, error) }); ok &&
		(len(args) == 0 || command == "setup" && slices.Equal(args, []string{"--remove"})) {
		lock, err := locking.Lock()
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	switch {
	case command == "setup" && (slices.Equal(args, []string{"--prepare"}) || slices.Equal(args, []string{"--prepare", "--explicit"})):
		return nil, s.Prepare(config.DefaultConfigPath(), paths, len(args) == 2)
	case command == "setup" && slices.Equal(args, []string{"--remove"}):
		if lifecycle != nil {
			if err := lifecycle.Remove(s, paths); err != nil {
				return nil, err
			}
		}
		if err := paths.ForgetCLI(); err != nil {
			return nil, err
		}
		return nil, s.Clear()
	case (command == "setup" || command == "first-run") && len(args) == 0:
		if lifecycle != nil {
			return nil, lifecycle.Setup(s, paths, command == "setup")
		}
		return nil, s.Prepare(config.DefaultConfigPath(), paths, command == "setup")
	case command == "restart" && len(args) == 0:
		if err := checkIdle(); err != nil {
			return nil, err
		}
		if lifecycle == nil {
			return nil, errors.New("restart is not available for this build")
		}
		return nil, lifecycle.Restart(paths)
	case command == "setup":
		return nil, errors.New("usage: cantrip setup [--status --json | --remove]")
	default:
		return nil, fmt.Errorf("usage: cantrip %s", command)
	}
}
