package setup

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/idle-hands-llc/cantrip/internal/install"
)

// MacLifecycle delegates GUI and Service Management operations to the app
// discovered from the running CLI, including when Homebrew invokes it via a symlink.
type MacLifecycle struct{}

func (MacLifecycle) Steps() []Step {
	return []Step{{ID: "microphone"}, {ID: "accessibility"}, {ID: "hotkey"}, {ID: "model"}, {ID: "login_item"}}
}

func (MacLifecycle) Setup(_ Store, paths install.Paths, explicit bool) error {
	if paths.AppBundle == "" {
		return errors.New("open Cantrip.app to run macOS setup")
	}
	if explicit {
		// An open-document event also reaches an already-running app, unlike launch arguments.
		return runMacCommand("/usr/bin/open", "-a", paths.AppBundle, paths.CLI)
	}
	return runMacCommand("/usr/bin/open", paths.AppBundle)
}

func (MacLifecycle) Remove(_ Store, paths install.Paths) error {
	return runMacHost(paths, "--remove-setup")
}

func (MacLifecycle) Restart(paths install.Paths) error {
	if err := runMacHost(paths, "--quit-for-restart"); err != nil {
		return err
	}
	return runMacCommand("/usr/bin/open", paths.AppBundle)
}

func runMacHost(paths install.Paths, option string) error {
	if paths.AppBundle == "" {
		return errors.New("this command requires the CLI bundled with Cantrip.app")
	}
	return runMacCommand(filepath.Join(paths.AppBundle, "Contents", "MacOS", "CantripApp"), option)
}

func runMacCommand(executable string, args ...string) error {
	out, err := exec.Command(executable, args...).CombinedOutput()
	if err != nil {
		if detail := strings.TrimSpace(string(out)); detail != "" {
			return errors.New(detail)
		}
		return fmt.Errorf("%s: %w", filepath.Base(executable), err)
	}
	return nil
}
