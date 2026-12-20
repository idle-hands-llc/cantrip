package main

import "github.com/idle-hands-llc/cantrip/internal/setup"

func init() {
	setupPolicy.TrackActivation = true
	setupLifecycle = setup.Linux{}
}
