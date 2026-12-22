package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/daemon"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/setup"
)

var (
	setupPolicy        = setup.Policy{Needed: 1, MinimumCompatible: 1}
	setupLifecycle     setup.Lifecycle // Supplied by the platform-specific first-run implementation.
	setupSessionEffect func(setup.Store, []string) error
)

func setupStore() setup.Store {
	policy := setupPolicy
	if setupLifecycle != nil {
		policy.Steps = setupLifecycle.Steps()
	}
	return setup.Store{Path: filepath.Join(config.StateDir(), "setup.json"), Policy: policy}
}

func runSetupCommand(command string, args []string) error {
	store := setupStore()
	if command == "setup" && len(args) > 0 && args[0] == "--linux-effect" && setupSessionEffect != nil {
		return setupSessionEffect(store, args[1:])
	}
	st, err := store.Dispatch(command, args, setupLifecycle, requireRestartIdle)
	if err == nil && st != nil {
		printJSON(st)
	}
	return err
}

func requireRestartIdle() error {
	res, err := daemon.SendCommand(config.DaemonSockPath(), "status")
	if err != nil {
		if isDaemonAbsentErr(err) {
			return nil
		}
		return fmt.Errorf("cannot determine daemon status: %w", err)
	}
	if res.State == nil {
		return errors.New("cannot determine daemon status")
	}
	if res.State.Phase != "idle" {
		return fmt.Errorf("daemon is %s; finish or cancel before restarting", res.State.Phase)
	}
	return nil
}

func notifySetup(st setup.Status) {
	if !st.Notify {
		return
	}
	fmt.Fprintln(os.Stderr, "cantrip:", st.Message)
	if st.CanRun {
		platform.Notify("Cantrip", st.Message)
		return
	}
	// A blocked serve exits immediately afterward; systemd could kill an async helper.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	platform.NotifyAndWait(ctx, "Cantrip", st.Message)
}
