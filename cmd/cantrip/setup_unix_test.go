//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/daemon"
	"github.com/idle-hands-llc/cantrip/internal/setup"
)

func prepareTestSetup(t *testing.T, bin string, env []string) {
	t.Helper()
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"setup"}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("setup %v: %v\n%s", args, err, out)
		}
		return out
	}
	run("--prepare")
	var st setup.Status
	if err := json.Unmarshal(run("--status", "--json"), &st); err != nil {
		t.Fatal(err)
	}
	for _, step := range st.Steps {
		if st.Outcomes[step.ID] == "" {
			run("--record-step", step.ID, string(setup.Completed))
		}
	}
}

// TestServeSetupPolicyProcess enters the real command handler with a future
// setup version, without adding setup-version overrides to the production CLI.
func TestServeSetupPolicyProcess(t *testing.T) {
	switch os.Getenv("TEST_SETUP_POLICY") {
	case "initial":
		setupPolicy.Steps = []setup.Step{{ID: "permission"}}
	case "current":
	case "compatible":
		setupPolicy.Needed = 2
	case "incompatible":
		setupPolicy.Needed = 2
		setupPolicy.MinimumCompatible = 2
	default:
		return
	}
	setupLifecycle = nil // This fixture exercises an isolated, test-only setup policy.
	if len(os.Args) > 2 {
		os.Args = append(os.Args[:1], os.Args[3:]...)
	}
	main()
	os.Exit(0)
}

func TestServeGatesDictationOnSetup(t *testing.T) {
	for _, tc := range []struct {
		policy, prepare, message string
		want                     setup.Kind
	}{
		{"initial", "", "setup is required", setup.NotStarted},
		{"initial", "initial", "setup is incomplete", setup.Incomplete},
		{"current", "current", "", setup.Current},
		{"incompatible", "current", "setup is incompatible", setup.Incompatible},
		{"compatible", "current", "setup changes are available", setup.Compatible},
	} {
		t.Run(string(tc.want), func(t *testing.T) {
			dir := shortPrivateTempDir(t)
			sock := filepath.Join(dir, "cantrip.sock")
			env := []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_SOCK=" + sock}
			host, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := func(ctx context.Context, policy string, args ...string) *exec.Cmd {
				cmd := exec.CommandContext(ctx, host, append([]string{"-test.run=^TestServeSetupPolicyProcess$", "--"}, args...)...)
				// Race instrumentation's default exit delay would let an async notifier finish.
				cmd.Env = append(env, "TEST_SETUP_POLICY="+policy, "GORACE=atexit_sleep_ms=0")
				return cmd
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if tc.prepare != "" {
				if out, err := command(ctx, tc.prepare, "setup", "--prepare").CombinedOutput(); err != nil {
					t.Fatalf("partial setup: %v: %s", err, out)
				}
			}
			out, err := command(ctx, tc.policy, "status", "--json", "--no-health").CombinedOutput()
			var status struct {
				Setup setup.Status `json:"setup"`
			}
			if err != nil || json.Unmarshal(out, &status) != nil || status.Setup.Kind != tc.want {
				t.Fatalf("status: %v: %s", err, out)
			}
			if !status.Setup.CanRun {
				notifier := "notify-send"
				if runtime.GOOS == "darwin" {
					notifier = "osascript"
				}
				writeFile(t, filepath.Join(dir, notifier), `#!/bin/sh
/bin/sleep 0.2
for arg do message=$arg; done
printf '%s\n' "$message" > "$HOME/notification"
`, 0o755)
				out, err = command(ctx, tc.policy, "serve").CombinedOutput()
				if err != nil || !bytes.Contains(out, []byte(tc.message)) {
					t.Fatalf("serve should stop without restart: %v: %s", err, out)
				}
				delivered, err := os.ReadFile(filepath.Join(dir, "notification"))
				if err != nil || !bytes.Contains(delivered, []byte(tc.message)) {
					t.Fatalf("serve exited before the setup notification: %v: %s", err, delivered)
				}
				assertMissing(t, sock)
				return
			}
			for _, first := range []bool{true, false} {
				var stderr bytes.Buffer
				serve := command(ctx, tc.policy, "serve")
				serve.Stderr = &stderr
				if err := serve.Start(); err != nil {
					t.Fatal(err)
				}
				ready := false
				for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					if res, err := daemon.SendCommand(sock, "status"); err == nil && res.OK {
						ready = true
						break
					}
				}
				_ = serve.Process.Kill()
				_ = serve.Wait()
				if !ready || tc.message != "" && bytes.Contains(stderr.Bytes(), []byte(tc.message)) != first {
					t.Fatalf("%s serve: ready %v, first %v: %s", tc.want, ready, first, &stderr)
				}
				if conn, err := net.Dial("unix", sock); err == nil {
					conn.Close()
					t.Fatal("daemon still serving")
				}
			}
		})
	}
}
