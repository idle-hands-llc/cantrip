package setup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/hypr"
	"github.com/idle-hands-llc/cantrip/internal/install"
)

// Linux delegates session effects to the installed shell setup functions.
type Linux struct{}

func (Linux) Steps() []Step {
	return []Step{
		{ID: "model"}, {ID: "units"}, {ID: "hypr-lua"}, {ID: "dofile", Optional: true},
		{ID: "plugin"}, {ID: "bar", Optional: true},
	}
}

func (Linux) Setup(store Store, paths install.Paths, explicit bool) error {
	st, err := store.Status()
	if err != nil {
		return err
	}
	if st.Kind == Newer {
		return errors.New(st.Message)
	}
	if st.Kind == Current && !st.ActivationPending && st.NextStep == "" {
		reopen := false
		for _, step := range st.Steps {
			outcome := st.Outcomes[step.ID]
			reopen = reopen || step.Optional && outcome == Declined
		}
		if !explicit || !reopen {
			return nil
		}
	}
	cfg, err := config.Load(config.DefaultConfigPath())
	if err != nil {
		return fmt.Errorf("load setup config: %w", err)
	}
	mode := "resume"
	if explicit {
		mode = "explicit"
	}
	lua := config.DefaultHyprLuaPath()
	owner := linuxLuaOwner(store)
	if st.Outcomes["hypr-lua"] == Completed {
		managed, err := os.Readlink(owner)
		if err == nil && lua != managed {
			return fmt.Errorf("CANTRIP_HYPR_LUA no longer resolves to %s; restore that path or run cantrip setup --remove before retrying", managed)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := runLinuxSetup(paths, "session-setup", mode, strings.TrimSpace(cfg.Hotkey), lua,
		hypr.RenderHyprLua(cfg.Hotkey, paths.CLILink), owner); err != nil {
		return fmt.Errorf("setup did not finish (%w); run cantrip setup to retry", err)
	}
	r, err := store.read()
	if err != nil || !r.ActivationPending {
		return err
	}
	r.ActivationPending = false
	return store.save(r)
}

func (Linux) Remove(store Store, paths install.Paths) error {
	st, err := store.Status()
	if err != nil || st.Kind == NotStarted {
		return err
	}
	owner := linuxLuaOwner(store)
	var lua string
	if st.Outcomes["hypr-lua"] == Completed {
		lua, err = os.Readlink(owner)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := runLinuxSetup(paths, "session-remove", lua, string(st.Outcomes["bar"])); err != nil {
		return err
	}
	if err := os.Remove(owner); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func linuxLuaOwner(store Store) string {
	return filepath.Join(filepath.Dir(store.Path), "setup-hypr-lua")
}

func (Linux) Restart(paths install.Paths) error {
	return runLinuxSetup(paths, "session-restart")
}

func runLinuxSetup(paths install.Paths, action string, args ...string) error {
	cmd := exec.Command("bash", append([]string{paths.SetupScript, action, paths.CLI, paths.UserUnitDir, paths.PluginDir}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
