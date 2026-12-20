//go:build linux || darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// checkoutWithUpdateScript returns a checkout of main, tracking a local origin, that holds
// scripts/update.sh and nothing to build.
func checkoutWithUpdateScript(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "work")
	origin := filepath.Join(root, "origin.git")
	makefile, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(work, "Makefile"), string(makefile), 0o644)
	for _, name := range []string{"update.sh", "linux.sh"} {
		path := filepath.Join("scripts", name)
		script, err := os.ReadFile(filepath.Join("..", "..", path))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(work, path), string(script), 0o755)
	}
	git(t, root, "init", "--quiet", "--bare", origin)
	git(t, work, "init", "--quiet", "-b", "main")
	git(t, work, "add", ".")
	git(t, work, "commit", "--quiet", "-m", "init")
	git(t, work, "remote", "add", "origin", origin)
	git(t, work, "push", "--quiet", "-u", "origin", "main")
	return work
}

func TestUpdateRefusesCheckoutOffMain(t *testing.T) {
	work := checkoutWithUpdateScript(t)
	git(t, work, "switch", "--quiet", "-c", "feature")
	cmd := exec.Command("make", "update")
	cmd.Dir = work
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("update on a feature branch succeeded:\n%s", out)
	}
	if !strings.Contains(string(out), "on feature, not main") {
		t.Fatalf("update output doesn't name the branch:\n%s", out)
	}
}

func TestUpdateRefusesUncommittedFiles(t *testing.T) {
	work := checkoutWithUpdateScript(t)
	if err := os.WriteFile(filepath.Join(work, "new.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", filepath.Join(work, "scripts", "update.sh")).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "uncommitted changes") {
		t.Fatalf("update with an untracked file: err=%v\n%s", err, out)
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be missing: %v", path, err)
	}
}

func TestUpdateRestartsBarWhenPanelDiffersFromLastRestart(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Omarchy bar is Linux only")
	}
	work := checkoutWithUpdateScript(t)
	writeFile(t, filepath.Join(work, "Makefile"), `build:
	@echo build >>"$(HOME)/make-targets"
install-built:
	@echo install-built >>"$(HOME)/make-targets"
install-local-asr:
	@echo install-local-asr >>"$(HOME)/make-targets"
`, 0o644)
	writeFile(t, filepath.Join(work, "omarchy-plugin", "Panel.qml"), "panel\n", 0o644)
	writeFile(t, filepath.Join(work, "README.md"), "readme\n", 0o644)
	git(t, work, "add", ".")
	git(t, work, "commit", "--quiet", "-m", "cantrip")
	git(t, work, "push", "--quiet")

	fakes := t.TempDir()
	restarted := filepath.Join(fakes, "restarted")
	fail := filepath.Join(fakes, "fail")
	writeFile(t, filepath.Join(fakes, "systemctl"), `#!/bin/sh
case "$2" in
    show) echo inactive ;;
    is-enabled) [ "$4" = cantrip-asr.service ] && [ -e "$HOME/asr-enabled" ] ;;
    *) exit 1 ;;
esac
`, 0o755)
	writeFile(t, filepath.Join(fakes, "omarchy-restart-shell"), "#!/bin/sh\ntouch '"+restarted+"'\n[ ! -e '"+fail+"' ]\n", 0o755)
	home, env := isolatedUpdateEnv(t, fakes)
	targets := filepath.Join(home, "make-targets")

	for i, step := range []struct {
		pull    string // the file a new upstream commit changes before this update, if any
		fail    bool   // the restart fails
		restart bool
	}{
		{"", false, true}, // no restart recorded yet
		{"README.md", false, false},
		{"omarchy-plugin/Panel.qml", true, true}, // the update still succeeds
		{"", false, true},                        // a retry with nothing new to pull
		{"", false, false},
	} {
		if step.pull != "" {
			// Push a change upstream, then step back so the update pulls it.
			writeFile(t, filepath.Join(work, step.pull), fmt.Sprintf("step %d\n", i), 0o644)
			git(t, work, "commit", "--quiet", "-am", "change")
			git(t, work, "push", "--quiet")
			git(t, work, "reset", "--quiet", "--hard", "HEAD~1")
		}
		os.Remove(restarted)
		os.Remove(fail)
		os.Remove(targets)
		wantTargets := "build\ninstall-built\n"
		if i == 2 {
			writeFile(t, filepath.Join(home, "asr-enabled"), "", 0o644)
		}
		if i >= 2 {
			wantTargets += "install-local-asr\n"
		}
		if step.fail {
			writeFile(t, fail, "", 0o644)
		}
		cmd := exec.Command("bash", filepath.Join(work, "scripts", "update.sh"))
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("step %d: update: %v\n%s", i, err, out)
		}
		if got, err := os.ReadFile(targets); err != nil || string(got) != wantTargets {
			t.Fatalf("step %d: Make targets = %q, want %q: %v", i, got, wantTargets, err)
		}
		_, err := os.Stat(restarted)
		if got := err == nil; got != step.restart {
			t.Fatalf("step %d: bar restarted = %v, want %v", i, got, step.restart)
		}
	}
}

func TestUpdateRefusesCommitsNotUpstream(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	for _, tc := range []struct{ platform, action string }{
		{"Linux", "make build\nmake install-built\n"},
		{"Darwin", "setup.sh update\n"},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			work, fakes := checkoutWithUpdateScript(t), t.TempDir()
			// Allow only basic tools and fakes, so a host Omarchy hook cannot run.
			for _, name := range []string{"bash", "dirname", "git", "sh"} {
				path, err := exec.LookPath(name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, filepath.Join(fakes, name)); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, filepath.Join(fakes, "uname"), "#!/bin/sh\necho "+tc.platform+"\n", 0o755)
			writeFile(t, filepath.Join(fakes, "make"), "#!/bin/sh\nprintf 'make %s\\n' \"$*\" >>\"$HOME/update-actions\"\n", 0o755)
			writeFile(t, filepath.Join(fakes, "systemctl"), `#!/bin/sh
case "$2" in
    show) echo inactive ;;
    *) exit 1 ;;
esac
`, 0o755)
			// The idle-service check needs timeout and probes for jq, even without a daemon.
			writeFile(t, filepath.Join(fakes, "timeout"), "#!/bin/sh\nshift\nexec \"$@\"\n", 0o755)
			writeFile(t, filepath.Join(fakes, "jq"), "#!/bin/sh\nexit 1\n", 0o755)
			writeFile(t, filepath.Join(work, "macos", "scripts", "setup.sh"), `mac_preflight() { :; }
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    printf 'setup.sh %s\n' "$*" >>"$HOME/update-actions"
fi
`, 0o644)
			writeFile(t, filepath.Join(work, "local.txt"), "local only\n", 0o644)
			git(t, work, "add", "local.txt", "macos/scripts/setup.sh")
			git(t, work, "commit", "--quiet", "-m", "local only")
			head := git(t, work, "rev-parse", "HEAD")
			if git(t, work, "rev-parse", "@{u}") == head {
				t.Fatal("fixture must start with a local-only commit")
			}

			home, env := isolatedUpdateEnv(t, fakes)
			env = append(env, "PATH="+fakes, "GIT_ALLOW_PROTOCOL=file", "GIT_CONFIG_NOSYSTEM=1")
			actions := filepath.Join(home, "update-actions")
			run := func() ([]byte, error) {
				cmd := exec.Command(filepath.Join(fakes, "bash"), filepath.Join(work, "scripts", "update.sh"))
				cmd.Env = env
				return cmd.CombinedOutput()
			}
			out, err := run()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() <= 0 {
				t.Fatalf("update with an unpushed commit did not refuse: %v\n%s", err, out)
			}
			if got := git(t, work, "rev-parse", "HEAD"); got != head {
				t.Fatalf("refused update changed HEAD: %s -> %s", head, got)
			}
			assertMissing(t, actions)

			// Change only the local origin: the same checkout should now reach installation.
			git(t, work, "push", "--quiet", "origin", "main")
			if got := git(t, work, "rev-parse", "@{u}"); got != head {
				t.Fatalf("tracking branch = %s, want %s", got, head)
			}
			if out, err := run(); err != nil {
				t.Fatalf("update with all commits upstream: %v\n%s", err, out)
			}
			if got, err := os.ReadFile(actions); err != nil || string(got) != tc.action {
				t.Fatalf("install actions = %q, want %q: %v", got, tc.action, err)
			}
		})
	}
}

func TestUpdateRefusesUnknownRunningDaemonBeforePull(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux user service guard")
	}
	work, fakes := checkoutWithUpdateScript(t), t.TempDir()
	git(t, work, "commit", "--quiet", "--allow-empty", "-m", "upstream change")
	git(t, work, "push", "--quiet")
	git(t, work, "reset", "--quiet", "--hard", "HEAD~1")
	before := git(t, work, "rev-parse", "HEAD")
	for _, state := range []string{"active", "activating"} {
		writeFile(t, filepath.Join(fakes, "systemctl"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >>\"$HOME/systemctl-calls\"\necho "+state+"\n", 0o755)
		cmd := exec.Command("bash", filepath.Join(work, "scripts", "update.sh"))
		home, env := isolatedUpdateEnv(t, fakes)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "systemctl --user status cantrip.service") ||
			state == "activating" && !strings.Contains(string(out), "systemctl --user stop cantrip.service") {
			t.Fatalf("update with %s daemon: %v\n%s", state, err, out)
		}
		calls := filepath.Join(home, "systemctl-calls")
		if got, err := os.ReadFile(calls); err != nil || string(got) != "--user show -p ActiveState --value cantrip.service\n" {
			t.Fatalf("update did more than check service status: %q, %v", got, err)
		}
		if after := git(t, work, "rev-parse", "HEAD"); after != before {
			t.Fatalf("updated checkout before confirming idle: %s -> %s", before, after)
		}
	}
}

func isolatedUpdateEnv(t *testing.T, fakes string) (home string, env []string) {
	t.Helper()
	home = t.TempDir()
	return home, []string{
		"HOME=" + home, "PATH=" + fakes + string(os.PathListSeparator) + os.Getenv("PATH"),
		"XDG_RUNTIME_DIR=" + t.TempDir(), "XDG_STATE_HOME=" + t.TempDir(),
	}
}
