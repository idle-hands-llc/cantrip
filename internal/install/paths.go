// Package install resolves application assets and the per-user CLI link.
package install

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/idle-hands-llc/cantrip/internal/config"
)

type Paths struct {
	CLI           string `json:"cli_path"`
	CLILink       string `json:"cli_link,omitempty"`
	Prefix        string `json:"install_prefix,omitempty"`
	AppBundle     string `json:"app_bundle,omitempty"`
	LibDir        string `json:"lib_dir,omitempty"`
	ShareDir      string `json:"share_dir,omitempty"`
	SetupScript   string `json:"setup_script,omitempty"`
	ASRProjectDir string `json:"asr_project_dir,omitempty"`
	OverlayDir    string `json:"overlay_dir,omitempty"`
	PluginDir     string `json:"omarchy_plugin_dir,omitempty"`
	UserUnitDir   string `json:"user_unit_dir,omitempty"`
	LicenseDir    string `json:"license_dir,omitempty"`
}

func Resolve() (Paths, error) {
	exe, err := os.Executable()
	if err != nil {
		return Paths{}, err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return Paths{}, err
	}
	dir := filepath.Dir(exe)
	p := Paths{CLI: exe}
	switch runtime.GOOS {
	case "darwin":
		contents := filepath.Dir(dir)
		if filepath.Base(dir) == "MacOS" && filepath.Base(contents) == "Contents" {
			p.AppBundle = filepath.Dir(contents)
			p.Prefix = p.AppBundle
			p.ShareDir = filepath.Join(contents, "Resources")
			p.LicenseDir = p.ShareDir
		}
	case "linux":
		p.CLILink = filepath.Join(config.StateDir(), "cli")
		p.Prefix = filepath.Dir(dir)
		p.LibDir = filepath.Join(p.Prefix, "lib", "cantrip")
		p.ShareDir = filepath.Join(p.Prefix, "share", "cantrip")
		p.SetupScript = filepath.Join(p.LibDir, "linux.sh")
		p.ASRProjectDir = filepath.Join(p.LibDir, "local-asr")
		p.OverlayDir = filepath.Join(p.ShareDir, "overlay")
		p.PluginDir = filepath.Join(p.ShareDir, "omarchy-plugin")
		p.UserUnitDir = filepath.Join(p.Prefix, "lib", "systemd", "user")
		p.LicenseDir = filepath.Join(p.Prefix, "share", "licenses", "cantrip")
	}
	return p, nil
}

// ThemeRenderer is the native helper beside the installed CLI or in its lib directory.
func (p Paths) ThemeRenderer() string {
	switch {
	case p.AppBundle != "":
		return filepath.Join(filepath.Dir(p.CLI), "CantripApp")
	case p.LibDir != "":
		return filepath.Join(p.LibDir, "cantrip-theme-render")
	default:
		return ""
	}
}

// BindingCLI uses the same stable link as the QML clients. Uninstalled CLI
// invocations (for example, when authoring a configuration) and a link whose
// binary is gone use their own binary.
func (p Paths) BindingCLI() string {
	if _, err := os.Readlink(p.CLILink); err == nil {
		if _, err := os.Stat(p.CLILink); err == nil {
			return p.CLILink
		}
	}
	return p.CLI
}

func (p Paths) RecordCLI() error {
	if p.CLILink == "" {
		return nil
	}
	if previous, err := os.Readlink(p.CLILink); err == nil && previous == p.CLI {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err // Never overwrite something other than a previous link.
	}
	dir := filepath.Dir(p.CLILink)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, ".cli-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	link := filepath.Join(tmp, "cli")
	if err := os.Symlink(p.CLI, link); err != nil {
		return err
	}
	return os.Rename(link, p.CLILink)
}

func (p Paths) ForgetCLI() error {
	if p.CLILink == "" {
		return nil
	}
	if _, err := os.Readlink(p.CLILink); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return os.Remove(p.CLILink)
}
