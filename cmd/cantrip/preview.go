package main

import (
	"fmt"
	"os"

	"github.com/idle-hands-llc/cantrip/internal/daemon"
)

func runPreview(args []string) {
	if rpc, ok := previewCommand(args); ok {
		runDaemonCommand(rpc)
		return
	}
	fmt.Fprintln(os.Stderr, "Usage: cantrip preview [start|stop|toggle] or cantrip preview stop --if-session <daemon-id> <session>")
	os.Exit(2)
}

func previewCommand(args []string) (string, bool) {
	if len(args) == 0 {
		return "preview_toggle", true
	}
	if len(args) == 1 {
		switch args[0] {
		case "start", "stop", "toggle":
			return "preview_" + args[0], true
		}
	}
	if len(args) == 4 && args[0] == "stop" && args[1] == "--if-session" {
		return daemon.PreviewStopCommand(args[2], args[3])
	}
	return "", false
}
