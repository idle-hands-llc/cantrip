//go:build linux || darwin

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/audio"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/daemon"
)

func TestPathsCommandRejectsUnsafeRuntimeDir(t *testing.T) {
	binPath := buildTestBin(t)
	base := shortPrivateTempDir(t)
	badDir := filepath.Join(base, "wide")
	if err := os.Mkdir(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	badCmd := exec.Command(binPath, "paths", "--json")
	badCmd.Env = []string{
		"HOME=" + base,
		"XDG_RUNTIME_DIR=" + badDir,
	}
	if err := badCmd.Run(); err == nil {
		t.Fatal("expected paths --json to exit non-zero on unsafe 0755 runtime dir")
	}
}

func startFakeDaemon(t *testing.T, sock string, reply string) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen fake daemon %s: %v", sock, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(c).ReadBytes('\n')
			_, _ = c.Write([]byte(reply + "\n"))
			_ = c.Close()
		}
	}()
}

func TestGlowStyleSaveReportsReloadDespiteBindingError(t *testing.T) {
	dir := shortPrivateTempDir(t)
	sock, host, binding := filepath.Join(dir, "d.sock"), filepath.Join(dir, "host.sock"), filepath.Join(dir, "hypr.lua")
	startFakeDaemon(t, sock, `{"ok":true}`)
	var reason string
	if runtime.GOOS == "darwin" {
		startFakeDaemon(t, host, `{"ok":false,"error":"hotkey rejected"}`)
		reason = "hotkey rejected"
	} else {
		writeFile(t, binding, "-- manually managed binding\n", 0600)
		reason = "ownership"
	}
	bin := buildTestBin(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "config", "set", "glow_style", "orbit", "--json")
	cmd.Env = []string{"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_SOCK=" + sock,
		"CANTRIP_HOST_SOCK=" + host, "CANTRIP_HYPR_LUA=" + binding}
	out, err := cmd.Output()
	var selection themeSelectionResult
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || json.Unmarshal(out, &selection) != nil ||
		!selection.Saved || !selection.Reloaded || !strings.Contains(selection.Error, reason) {
		t.Fatalf("save with rejected binding: %v, %s", err, out)
	}
}

func TestStatusPreviewKeepsUTF8CharactersIntact(t *testing.T) {
	dir := shortPrivateTempDir(t)
	sock := filepath.Join(dir, "d.sock")
	startFakeDaemon(t, sock, `{"ok":true,"state":{"phase":"idle","last_text":"`+strings.Repeat("猫", 25)+`"}}`)
	cmd := exec.Command(buildTestBin(t), "status", "--no-health")
	cmd.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_SOCK=" + sock}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), `"`+strings.Repeat("猫", 23)+`…"`) {
		t.Fatalf("status did not show a valid truncated transcript: %v\n%s", err, out)
	}
}

func makeFakeHyprctlBinDir(t *testing.T, base string) string {
	t.Helper()
	binDir := filepath.Join(base, "fakebin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	hyprctl := filepath.Join(binDir, "hyprctl")
	if err := os.WriteFile(hyprctl, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return binDir
}

func TestRetryAndCopyHandleArgumentsWithoutContactingDaemon(t *testing.T) {
	binPath := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sock := filepath.Join(dir, "d.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, command := range []string{"retry", "copy"} {
		for _, arg := range []string{"-h", "--help", "unexpected"} {
			cmd := exec.Command(binPath, command, arg)
			cmd.Env = []string{"HOME=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_SOCK=" + sock}
			out, err := cmd.CombinedOutput()
			if arg == "unexpected" {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 2 || len(out) == 0 {
					t.Fatalf("%s %s did not reject the argument: %v, %s", command, arg, err, out)
				}
			} else {
				if err != nil || !bytes.Contains(out, []byte("Usage:")) {
					t.Fatalf("%s %s did not show recovery help: %v, %s", command, arg, err, out)
				}
				if command == "retry" {
					for _, phrase := range []string{"remote recognizer", "cleanup service", ".wav.saved", "downgrade"} {
						if !bytes.Contains(out, []byte(phrase)) {
							t.Errorf("retry %s help is missing %q", arg, phrase)
						}
					}
				}
			}
		}
	}
	// No connection means neither ASR nor a clipboard helper could have been invoked.
	if err := listener.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if conn, err := listener.Accept(); err == nil {
		conn.Close()
		t.Fatal("argument handling contacted the daemon")
	} else if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestDemoHelpListsGlowStyles(t *testing.T) {
	cmd := exec.Command(buildTestBin(t), "demo", "--help")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("demo --help: %v, %s", err, out)
	}
	for _, style := range config.GlowStyles {
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(style) + `\b`).Match(out) {
			t.Errorf("demo --help did not list %q", style)
		}
	}
}

func TestCleanupStatusAndRemovedBench(t *testing.T) {
	binPath := buildTestBin(t)
	dir := shortPrivateTempDir(t)
	sock := filepath.Join(dir, "d.sock")
	configPath := filepath.Join(dir, "config.toml")
	cachePath := filepath.Join(dir, "bench.json")
	const cache = "legacy user cache"
	if err := os.WriteFile(cachePath, []byte(cache), 0o600); err != nil {
		t.Fatal(err)
	}
	traffic := make(chan string, 1)
	cleanup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case traffic <- r.Method + " " + r.URL.Path:
		default:
		}
		_, _ = w.Write([]byte(`{"output_text":"edited"}`))
	}))
	defer cleanup.Close()
	writeConfig := func(model string) {
		t.Helper()
		raw := "[asr]\nmode = 'local'\n[postprocess]\nenabled = true\nendpoint = '" + cleanup.URL + "/responses'\n" +
			"model = 'fallback-model'\nmodels = ['', ' " + model + " ', 'backup-model']\nbench_interval_min = 1\nhedge_ms = 1\n"
		if err := os.WriteFile(configPath, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("first-model")
	env := []string{
		"HOME=" + dir, "PATH=" + dir, "XDG_RUNTIME_DIR=" + dir, "CANTRIP_SOCK=" + sock,
		"CANTRIP_CONFIG=" + configPath, "CANTRIP_HYPR_LUA=" + filepath.Join(dir, "hypr.lua"), "CANTRIP_BENCH_CACHE=" + cachePath,
	}
	run := func(args ...string) ([]byte, error) {
		cmd := exec.Command(binPath, args...)
		cmd.Env = env
		return cmd.CombinedOutput()
	}
	assertStatus := func(model string) {
		t.Helper()
		out, err := run("status", "--no-health")
		if err != nil || !strings.Contains(string(out), model) || strings.Contains(string(out), "backup-model") || strings.Contains(string(out), "fallback-model") {
			t.Errorf("status should show only cleanup model %q: %v, %s", model, err, out)
		}
	}
	assertStatus("first-model") // Use the resolved file setting when the daemon is stopped.
	assertHotkey := func(want string) {
		t.Helper()
		out, err := run("status", "--json", "--no-health")
		var status struct{ Hotkey string }
		if err != nil || json.Unmarshal(out, &status) != nil || status.Hotkey != want {
			t.Fatalf("stopped status hotkey, want %q: %v, %s", want, err, out)
		}
	}
	assertHotkey(config.Default().Hotkey)
	if out, err := run("config", "set", "hotkey", "ALT + SPACE"); err != nil {
		t.Fatalf("edit hotkey: %v, %s", err, out)
	}
	assertHotkey("ALT + SPACE")
	startTestDaemon(t, binPath, sock, env, "status")
	writeConfig("next-model")
	assertStatus("first-model") // The daemon has not loaded the file's new settings yet.
	if out, err := run("reload"); err != nil {
		t.Fatalf("reload: %v, %s", err, out)
	}
	assertStatus("next-model")
	out, err := run("status", "--no-health", "--json")
	if err != nil {
		t.Fatalf("status --json: %v, %s", err, out)
	}
	var status struct{ State map[string]any }
	if err := json.Unmarshal(out, &status); err != nil {
		t.Fatalf("decode status: %v, %s", err, out)
	}
	if got := status.State["postprocess_model"]; got != "next-model" {
		t.Errorf("JSON cleanup model = %v, want next-model", got)
	}
	for _, field := range []string{"bench_checked_at", "postprocess_candidates"} {
		if _, ok := status.State[field]; ok {
			t.Errorf("JSON status still includes %q", field)
		}
	}
	var exit *exec.ExitError
	if out, err := run("bench"); !errors.As(err, &exit) {
		t.Errorf("CLI bench should be rejected: %v, %s", err, out)
	}
	if res, err := daemon.SendCommand(sock, "bench"); err != nil || res.OK {
		t.Errorf("daemon bench should be rejected: %v, %+v", err, res)
	}
	select {
	case hit := <-traffic:
		t.Errorf("unexpected cleanup traffic without a result: %s", hit)
	case <-time.After(100 * time.Millisecond):
	}
	if got, err := os.ReadFile(cachePath); err != nil || string(got) != cache {
		t.Errorf("legacy cache was changed: %v, %q", err, got)
	}
}

func TestCopyCommandCopiesFullDaemonResult(t *testing.T) {
	binPath := buildTestBin(t)
	text := "From synthetic dictation\n" + strings.Repeat("こんにちは — café 🎙\n", 40) + "final line"
	asr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"text": text})
	}))
	defer asr.Close()

	dir := shortPrivateTempDir(t)
	sock := filepath.Join(dir, "d.sock")
	configPath := filepath.Join(dir, "config.toml")
	clipboard := filepath.Join(dir, "clipboard")
	failCopy := filepath.Join(dir, "fail-copy")
	delayCopy := filepath.Join(dir, "delay-copy")
	fakeBin := filepath.Join(dir, "bin")
	failed := filepath.Join(dir, "cantrip", "failed")
	for _, path := range []string{fakeBin, failed} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	copyHelper, checkArgs := "pbcopy", `[ "$#" -eq 0 ]`
	if runtime.GOOS == "linux" {
		copyHelper, checkArgs = "wl-copy", `[ "$#" -eq 2 ] && [ "$1" = --type ] && [ "$2" = "text/plain;charset=utf-8" ]`
	}
	script := "#!/bin/sh\nset -e\n" + checkArgs + " || exit 1\n" + `
[ ! -e "$FAIL_COPY" ]
if [ -e "$DELAY_COPY" ]; then
    printf '%s\n' "$$" >"$DELAY_COPY"
    /bin/sleep 5
fi
/bin/cat >"$CLIPBOARD"
`
	copyPath := filepath.Join(fakeBin, copyHelper)
	if err := os.WriteFile(copyPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" {
		// First-exec checks can queue on macOS; keep them out of the daemon's clipboard deadline.
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		warm := exec.CommandContext(ctx, copyPath)
		warm.Env = []string{"CLIPBOARD=" + filepath.Join(dir, "warm-clipboard")}
		if output, err := warm.CombinedOutput(); err != nil {
			t.Fatalf("warm fake %s: %v, %s", copyHelper, err, output)
		}
	}
	cfg := "sounds = false\n[asr]\nmode = 'remote'\nremote_endpoint = '" + asr.URL + "'\n[postprocess]\nenabled = false\n"
	if err := os.WriteFile(configPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"HOME=" + dir, "PATH=" + fakeBin, "XDG_RUNTIME_DIR=" + dir, "XDG_STATE_HOME=" + dir,
		"CANTRIP_CONFIG=" + configPath, "CANTRIP_SOCK=" + sock, "CANTRIP_HYPR_LUA=" + filepath.Join(dir, "hypr.lua"),
		"CLIPBOARD=" + clipboard, "FAIL_COPY=" + failCopy, "DELAY_COPY=" + delayCopy,
	}
	startTestDaemon(t, binPath, sock, env, "status")
	waitForState := func(ready func(*daemon.StateSnapshot) bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			if res, err := daemon.SendCommand(sock, "status"); err == nil && res.State != nil && ready(res.State) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out waiting for the daemon")
	}
	runCLI := func(cmd string) (stdout, stderr string, err error) {
		p := exec.Command(binPath, cmd)
		p.Env = env
		var stderrBuf bytes.Buffer
		p.Stderr = &stderrBuf
		out, err := p.Output()
		return string(out), stderrBuf.String(), err
	}
	waitForState(func(state *daemon.StateSnapshot) bool { return state.Phase == "idle" })
	if _, stderr, err := runCLI("copy"); err == nil || strings.TrimSpace(stderr) == "" {
		t.Fatalf("expected copy to fail visibly before a successful dictation: %v, %s", err, stderr)
	}
	if _, err := os.Stat(clipboard); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("copy without a result touched the clipboard: %v", err)
	}

	wav := audio.EncodeWAV(make([]byte, 16000), 16000)
	const pendingName = "20261214T162901.123-1.wav"
	if err := os.WriteFile(filepath.Join(failed, pendingName), wav, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, stderr, err := runCLI("retry"); err != nil {
		t.Fatalf("retry: %v, %s%s", err, out, stderr)
	}
	waitForState(func(state *daemon.StateSnapshot) bool { return state.Phase == "idle" && state.LastText == text })
	if got, err := os.ReadFile(filepath.Join(failed, pendingName+".saved")); err != nil || !bytes.Equal(got, wav) {
		t.Fatalf("retry did not retain original WAV as resolved: %v", err)
	}
	if _, stderr, err := runCLI("retry"); err == nil || !strings.Contains(stderr, "no unresolved recording") {
		t.Fatalf("retry did not skip resolved WAV: %v, %s", err, stderr)
	}
	if err := os.Remove(clipboard); err != nil {
		t.Fatal(err)
	}
	if out, stderr, err := runCLI("copy"); err != nil || strings.Contains(out+stderr, "From synthetic dictation") {
		t.Fatalf("copy failed or printed transcript: %v, %s%s", err, out, stderr)
	}
	if got, err := os.ReadFile(clipboard); err != nil || string(got) != text {
		t.Fatalf("clipboard does not contain the full result (%d bytes, want %d): %v", len(got), len(text), err)
	}
	if err := os.WriteFile(failCopy, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runCLI("copy"); err == nil || strings.TrimSpace(stderr) == "" {
		t.Fatalf("expected a visible clipboard failure: %v, %s", err, stderr)
	}
	if err := os.Remove(failCopy); err != nil {
		t.Fatal(err)
	}

	const newerClipboard = "newer clipboard contents"
	if err := os.WriteFile(clipboard, []byte(newerClipboard), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(delayCopy, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Under load the deadline can fire before the helper records its PID.
	const maxSlowCopies = 3
	var pidText []byte
	for attempt := 1; attempt <= maxSlowCopies && len(pidText) == 0; attempt++ {
		out, stderr, err := runCLI("copy")
		var res daemon.Response
		if err == nil || json.Unmarshal([]byte(out), &res) != nil || res.OK || res.Error == "" {
			t.Fatalf("slow copy %d must get a daemon failure response before the CLI deadline: %v, %s%s", attempt, err, out, stderr)
		}
		if got, err := os.ReadFile(clipboard); err != nil || string(got) != newerClipboard {
			t.Fatalf("slow copy %d changed the clipboard: %q, %v", attempt, got, err)
		}
		pidText, err = os.ReadFile(delayCopy)
		if err != nil {
			t.Fatal(err)
		}
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
	if err != nil || pid <= 0 {
		t.Fatalf("slow clipboard helper didn't record a PID after up to %d attempts: %q", maxSlowCopies, pidText)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("timed-out clipboard helper can still run (pid %d): %v", pid, err)
	}
}

func TestConfigSetSurfacesDaemonReloadErrorsAndASRModeMismatch(t *testing.T) {
	binPath := buildTestBin(t)

	newEnv := func(dir, sock, binDir string) []string {
		return []string{
			"HOME=" + dir,
			"PATH=" + binDir,
			"XDG_RUNTIME_DIR=" + dir,
			"CANTRIP_CONFIG=" + filepath.Join(dir, "config.toml"),
			"CANTRIP_SOCK=" + sock,
			"CANTRIP_HOST_SOCK=" + filepath.Join(dir, "h.sock"),
			"CANTRIP_HYPR_LUA=" + filepath.Join(dir, "hypr.lua"),
			"HYPRLAND_INSTANCE_SIGNATURE=",
		}
	}

	t.Run("daemon_reload_ok_false_fails", func(t *testing.T) {
		dir := shortPrivateTempDir(t)
		sock := filepath.Join(dir, "d.sock")
		binDir := makeFakeHyprctlBinDir(t, dir)
		startFakeDaemon(t, sock, `{"ok":false,"error":"busy recording"}`)

		cmd := exec.Command(binPath, "config", "set", "glow_style", "tide")
		cmd.Env = newEnv(dir, sock, binDir)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected non-zero exit when daemon reload returns ok:false, got output: %s", string(out))
		}
		got := string(out)
		if !strings.Contains(got, "did not reload: busy recording") {
			t.Fatalf("unexpected stderr: %q", got)
		}
		if strings.Contains(got, "Updated ") {
			t.Fatalf("must not print Updated line on reload failure: %q", got)
		}
	})

	t.Run("asr_mode_env_override_mismatch_fails", func(t *testing.T) {
		dir := shortPrivateTempDir(t)
		sock := filepath.Join(dir, "d.sock")
		binDir := makeFakeHyprctlBinDir(t, dir)
		startFakeDaemon(t, sock, `{"ok":true,"phase":"idle","state":{"asr_mode":"remote"}}`)

		cmd := exec.Command(binPath, "config", "set", "asr.mode", "local")
		cmd.Env = newEnv(dir, sock, binDir)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected non-zero exit when daemon effective asr_mode mismatches saved value, got output: %s", string(out))
		}
		got := string(out)
		if !strings.Contains(got, "saved asr.mode = local") || !strings.Contains(got, "using asr.mode = remote") {
			t.Fatalf("expected error naming both local and remote modes, got: %q", got)
		}
		if strings.Contains(got, "Updated ") {
			t.Fatalf("must not print Updated line on asr.mode mismatch: %q", got)
		}
	})

	t.Run("absent_daemon_socket_succeeds", func(t *testing.T) {
		dir := shortPrivateTempDir(t)
		sock := filepath.Join(dir, "absent.sock")
		binDir := makeFakeHyprctlBinDir(t, dir)

		cmd := exec.Command(binPath, "config", "set", "asr.mode", "local")
		cmd.Env = newEnv(dir, sock, binDir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected success when daemon socket is absent, got err=%v output=%s", err, string(out))
		}
		if !strings.Contains(string(out), "Updated asr.mode = local") {
			t.Fatalf("expected Updated line on absent daemon, got: %q", string(out))
		}
	})
}
