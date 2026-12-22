package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/hypr"
	"github.com/idle-hands-llc/cantrip/internal/install"
	"github.com/idle-hands-llc/cantrip/internal/platform"
)

// Linux delegates session effects to the installed shell setup functions.
type Linux struct{}

func (Linux) Steps() []Step {
	return []Step{
		{ID: "model"}, {ID: "units"}, {ID: "hypr-lua"}, {ID: "dofile", Optional: true},
		{ID: "plugin"}, {ID: "bar", Optional: true},
	}
}

func (Linux) Lock() (io.Closer, error) {
	dir := config.RuntimeDir()
	if err := platform.ValidateRuntimeDir(dir); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "setup.lock"), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("another Cantrip setup, restart or removal is in progress: %w", err)
	}
	return lock, nil
}

func (Linux) Setup(store Store, paths install.Paths, explicit bool) error {
	st, err := store.Status()
	if err != nil {
		return err
	}
	if st.Kind == Newer {
		return errors.New(st.Message)
	}
	mode := "resume"
	if explicit {
		mode = "explicit"
	} else if st.Kind == Current && !st.ActivationPending && st.DofilePending == "" && st.NextStep == "" {
		return nil
	}
	if err := runLinuxSetup(paths, "session-setup", mode); err != nil {
		return fmt.Errorf("setup did not finish (%w); run cantrip setup to retry", err)
	}
	return nil
}

func (Linux) Remove(store Store, paths install.Paths) error {
	st, err := store.Status()
	if err != nil || st.Kind == NotStarted {
		return err
	}
	if st.Kind == Newer {
		return errors.New(st.Message)
	}
	return runLinuxSetup(paths, "session-remove")
}

func (Linux) Restart(paths install.Paths) error {
	return runLinuxSetup(paths, "session-restart")
}

func runLinuxSetup(paths install.Paths, action string, args ...string) error {
	cmd := exec.Command("bash", append([]string{paths.SetupScript, action, paths.CLI, paths.UserUnitDir, paths.PluginDir}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

type linuxSetupConfig struct {
	Bundled            bool   `json:"bundled"`
	ASRMode            string `json:"asr_mode"`
	ASRPrefer          string `json:"asr_prefer"`
	LocalEndpoint      string `json:"local_endpoint"`
	LocalModel         string `json:"local_model"`
	PostprocessEnabled bool   `json:"postprocess_enabled"`
}

func linuxConfig(paths install.Paths, w io.Writer) error {
	path := config.DefaultConfigPath()
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect setup config: %w", err)
	}
	if info != nil && !info.Mode().IsRegular() {
		return fmt.Errorf("setup config is not a regular file; reconcile %s and retry", path)
	}
	cfg, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("load setup config: %w", err)
	}
	targets := asr.ResolveTargets(cfg)
	if len(targets) == 0 {
		return errors.New("no recognizer configured; check the [asr] settings before retrying setup")
	}
	endpoint, model := cfg.ResolvedLocalASR()
	bundledEndpoint, bundledModel := config.Default().ResolvedLocalASR()
	linkStatus := "ready"
	if _, err := os.Readlink(paths.CLILink); errors.Is(err, os.ErrNotExist) {
		linkStatus = "repair"
	} else if err != nil {
		linkStatus = "blocked"
	} else if target, err := os.Stat(paths.CLILink); errors.Is(err, os.ErrNotExist) {
		linkStatus = "repair"
	} else if err != nil || !target.Mode().IsRegular() || target.Mode().Perm()&0o111 == 0 {
		linkStatus = "blocked"
	} else if own, err := os.Stat(paths.CLI); err == nil && !os.SameFile(own, target) {
		linkStatus = "repair" // The shortcut would start another installed copy.
	}
	return json.NewEncoder(w).Encode(struct {
		Expected      linuxSetupConfig `json:"expected"`
		Hotkey        string           `json:"hotkey"`
		LuaPath       string           `json:"lua_path"`
		ConfigPresent bool             `json:"config_present"`
		CLILink       string           `json:"cli_link"`
		CLILinkStatus string           `json:"cli_link_status"`
	}{
		Expected: linuxSetupConfig{
			Bundled: targets[0].Kind == "local" && endpoint == bundledEndpoint && model == bundledModel,
			ASRMode: cfg.EffectiveASRMode(), ASRPrefer: cfg.EffectiveASRPrefer(),
			LocalEndpoint: endpoint, LocalModel: model, PostprocessEnabled: cfg.PostProcess.Enabled,
		},
		Hotkey: strings.TrimSpace(cfg.Hotkey), LuaPath: config.DefaultHyprLuaPath(), ConfigPresent: info != nil,
		CLILink: paths.CLILink, CLILinkStatus: linkStatus,
	})
}

// SessionEffect is the private bridge for the installed Linux shell. Shell
// success is not an activation acknowledgement or an ownership receipt.
func (Linux) SessionEffect(store Store, paths install.Paths, args []string, w io.Writer) error {
	if len(args) == 0 {
		return errors.New("missing Linux setup action")
	}
	r, err := store.read()
	if err != nil {
		return err
	}
	st := store.status(r)
	action, args := args[0], args[1:]
	if action == "binding-state" && len(args) == 1 {
		state, err := hypr.BindingState(args[0])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, state)
		return err
	}
	if action == "reconsider" && len(args) == 2 {
		if args[0] == "dofile" && Outcome(args[1]) == Declined && r.Outcomes["dofile"] != "" {
			if st.Kind == Newer || r.WorkingVersion != store.Policy.Needed || r.DofilePending != "" {
				return errors.New("cannot retire the prior dofile choice while setup or dofile repair is outstanding")
			}
			if err := linuxLuaAction(store, st, paths, "dofile-declined", w); err != nil {
				return err
			}
			r.Outcomes["dofile"] = Declined
			return store.save(r)
		}
		return store.recordStep(args[0], Outcome(args[1]), true)
	}
	if (action == "dofile-begin" && len(args) != 1) || (action != "dofile-begin" && len(args) != 0) {
		return fmt.Errorf("unexpected arguments to Linux setup action %q", action)
	}
	if action == "config" {
		return linuxConfig(paths, w)
	}
	if st.Kind == Newer {
		return errors.New(st.Message)
	}
	switch action {
	case "lua-check", "lua-status", "lua-installed", "lua-install", "lua-activate", "lua-activate-pending", "lua-pre-remove", "lua-remove":
		return linuxLuaAction(store, st, paths, action, w)
	case "activation-needed":
		return store.requireLinuxActivation(false)
	case "activation-verified":
		if !st.ActivationPending || st.NextStep != "" || r.DofilePending != "" {
			return errors.New("setup has no activation ready to acknowledge")
		}
		if err := linuxLuaAction(store, st, paths, action, w); err != nil {
			return err
		}
		r.ActivationPending, r.ActivationLua, r.ActivationRepair = false, false, false
		return store.save(r)
	case "dofile-begin", "dofile-verified":
		if r.WorkingVersion != store.Policy.Needed || (st.NextStep != "dofile" && r.Outcomes["dofile"] == "") {
			return fmt.Errorf("finish %s before changing the Hyprland dofile", st.NextStep)
		}
		if action == "dofile-begin" {
			if !filepath.IsAbs(args[0]) || r.DofilePending != "" {
				return errors.New("Cantrip dofile repair requires an absolute config path and no existing repair")
			}
			r.DofilePending = args[0]
			if st.Kind == Current {
				r.markLinuxActivation(false)
			}
		} else {
			if r.DofilePending == "" {
				return errors.New("no pending Cantrip dofile to verify")
			}
			if err := linuxLuaAction(store, st, paths, "dofile-verified", w); err != nil {
				return err
			}
			r.DofilePending = ""
			r.Outcomes["dofile"] = Completed
		}
		return store.save(r)
	case "bar-begin", "bar-verified", "bar-clear", "bar-settle":
		if st.NextStep != "bar" && r.Outcomes["bar"] == "" {
			return fmt.Errorf("finish %s before changing bar ownership", st.NextStep)
		}
		switch action {
		case "bar-begin":
			r.BarAttempt = "attempted"
		case "bar-verified":
			if r.BarAttempt != "attempted" {
				return errors.New("no pending Cantrip bar action to verify")
			}
			r.BarAttempt = "verified"
		case "bar-clear":
			r.BarAttempt = ""
		case "bar-settle":
			if r.BarAttempt != "verified" {
				return nil
			}
			r.BarAttempt = ""
		}
		return store.save(r)
	}
	return fmt.Errorf("unknown Linux setup action %q", action)
}

func (s Store) requireLinuxActivation(lua bool) error {
	r, err := s.read()
	if err != nil {
		return err
	}
	st := s.status(r)
	if st.Kind == Newer {
		return errors.New(st.Message)
	}
	if st.Kind != Current {
		return nil
	}
	r.markLinuxActivation(lua)
	return s.save(r)
}

func (r *record) markLinuxActivation(lua bool) {
	if !r.ActivationPending {
		r.ActivationRepair = true
	}
	r.ActivationPending = true
	r.ActivationLua = r.ActivationLua || lua
}

func linuxLuaAction(store Store, st Status, paths install.Paths, action string, w io.Writer) error {
	m := hypr.ManagedLua{
		Path: config.DefaultHyprLuaPath(), Owner: hypr.LuaOwner(filepath.Dir(store.Path)), CLI: paths.BindingCLI(), LegacyCLI: paths.CLI,
	}
	if action == "lua-remove" || action == "lua-pre-remove" {
		destination, err := os.Readlink(m.Owner)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		m.Path = destination
		if action == "lua-pre-remove" {
			return m.CheckRemoval()
		}
		if err := m.Remove(); err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, destination)
		return err
	}
	cfg, err := config.Load(config.DefaultConfigPath())
	if err != nil {
		return err
	}
	switch action {
	case "lua-install":
		firstSetup := st.Kind == Incomplete && st.NextStep == "hypr-lua"
		return m.Install(cfg.Hotkey, firstSetup, func() error { return store.requireLinuxActivation(true) })
	case "lua-activate", "lua-activate-pending":
		return m.Reload(cfg.Hotkey, action == "lua-activate")
	case "dofile-verified":
		return m.ConfirmLoaded(cfg.Hotkey)
	case "dofile-declined":
		return m.RetireVerified(cfg.Hotkey)
	case "lua-status", "activation-verified":
		pending, err := m.ReloadPending(cfg.Hotkey)
		if err != nil {
			return err
		}
		if action == "activation-verified" {
			if pending {
				return errors.New("Hyprland binding reload pending; retry activation")
			}
			return nil
		}
		state := "current"
		if pending {
			state = "pending"
		}
		_, err = fmt.Fprintln(w, state)
		return err
	case "lua-installed":
		return m.CheckInstalled(cfg.Hotkey)
	default:
		return m.Check(cfg.Hotkey)
	}
}
