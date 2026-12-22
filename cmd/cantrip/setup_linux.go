package main

import (
	"os"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/install"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/setup"
)

func init() {
	platform.BindingStateDir = config.StateDir
	linux := setup.Linux{}
	setupPolicy.TrackActivation = true
	setupLifecycle = linux
	setupSessionEffect = func(store setup.Store, args []string) error {
		paths, err := install.Resolve()
		if err != nil {
			return err
		}
		return linux.SessionEffect(store, paths, args, os.Stdout)
	}
}
