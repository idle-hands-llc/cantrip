package main

import "github.com/idle-hands-llc/cantrip/internal/setup"

func init() {
	setupLifecycle = setup.MacLifecycle{}
}
