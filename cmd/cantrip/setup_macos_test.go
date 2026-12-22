//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const macFixtureIdentity = "0123456789ABCDEF0123456789ABCDEF01234567"

// One copy of the fixture tools serves the whole test binary. Endpoint security on a Mac scans
// each new executable file on its first run, about 0.2 s each and seconds under load, so a fresh
// copy per tool and fixture made these tests take minutes and run past go test's timeout.
var macTools struct {
	once      sync.Once
	dir, stub string
	err       error
}

func macToolStub(t *testing.T) string {
	t.Helper()
	macTools.once.Do(func() {
		var data []byte
		if data, macTools.err = os.ReadFile(filepath.Join("..", "..", "scripts/testdata/mac-tools")); macTools.err != nil {
			return
		}
		if macTools.dir, macTools.err = os.MkdirTemp("", "cantrip-mac-tools-"); macTools.err != nil {
			return
		}
		macTools.stub = filepath.Join(macTools.dir, "mac-tools")
		macTools.err = os.WriteFile(macTools.stub, data, 0o555)
	})
	if macTools.err != nil {
		t.Fatal(macTools.err)
	}
	return macTools.stub
}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, dir := range []string{macTools.dir, testBin.dir} {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}
	os.Exit(code)
}

func TestMacSetupPreflight(t *testing.T) {
	for _, tc := range []struct{ marker, reached string }{
		{"wrong-os", "uname -s"},
		{"intel", "uname -m"},
		{"old-macos", "sw_vers "},
		{"old-swift", "swift "},
		{"no-sdk", "lookup macOS SDK\n"},
		{"invalid-sdk", "lookup macOS SDK\n"},
		{"no-identity", "security find-certificate "},
		{"orphan-cert", "security find-certificate "},
		{"keychain-error", "security find-certificate "},
		{"ambiguous-identity", "security find-identity "},
		{"malformed-identity", "security find-identity "},
		{"link-file", ""},
		{"link-dir", ""},
		{"link-symlink", ""},
		{"app-symlink", ""},
		{"app-unrelated", "codesign "},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			f := newMacSetupFixture(t)
			f.mark(t, tc.marker)
			answer := "yes\n"
			switch tc.marker {
			case "no-identity":
				answer = "n\n"
			case "orphan-cert", "keychain-error":
				f.mark(t, "no-identity")
			case "link-file":
				writeFile(t, f.link(), "unrelated CLI\n", 0o755)
			case "link-dir":
				writeFile(t, filepath.Join(f.link(), "keep"), "unrelated directory\n", 0o600)
			case "link-symlink":
				f.symlink(t, "missing-but-unrelated", f.link())
			case "app-symlink":
				f.symlink(t, "not-our-app", f.app())
			case "app-unrelated":
				writeFile(t, f.cli(), "unrelated executable\n", 0o755)
			}
			if out, err := f.run(answer, "make", "setup"); err == nil {
				t.Fatalf("unsafe setup succeeded:\n%s", out)
			}
			if calls := f.calls(t); !strings.Contains(calls, tc.reached) {
				t.Fatalf("did not reach %q:\n%s", tc.reached, calls)
			}
			f.noCalls(t, "openssl ", "security import", "go ", "osascript ", "open ", "move installed app\n", "provider probe\n")
			assertMissing(t, f.config())
			switch tc.marker {
			case "link-file":
				f.contents(t, f.link(), "unrelated CLI\n")
			case "link-dir":
				f.contents(t, filepath.Join(f.link(), "keep"), "unrelated directory\n")
			case "link-symlink":
				f.linkTarget(t, f.link(), "missing-but-unrelated")
			case "app-symlink":
				f.linkTarget(t, f.app(), "not-our-app")
			case "app-unrelated":
				f.contents(t, f.cli(), "unrelated executable\n")
			}
		})
	}
}

func TestMacSetupInstallsBundleAndKeepsExistingConfig(t *testing.T) {
	f := newMacSetupFixture(t)
	if out, err := f.run("", "make", "-n", "setup"); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	assertMissing(t, filepath.Join(f.home, "calls"))
	f.mark(t, "trusted-identity")
	f.mark(t, "clt-only")
	if out, err := f.run("", "make", "setup"); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	if calls := f.calls(t); !strings.Contains(calls, "launch app\n") {
		t.Fatalf("setup did not launch the app:\n%s", calls)
	}
	f.contents(t, filepath.Join(f.app(), "signing-identity"), macFixtureIdentity+"\n")
	f.contents(t, f.config(), "[asr]\nmode = \"local\"\n[postprocess]\nenabled = false\n")
	f.contents(t, filepath.Join(f.app(), "Contents/Resources/CantripApp_CantripApp.bundle/EdgeGlow.metal"), "shader fixture\n")
	f.contents(t, f.executable(), "new app\n")
	f.linkTarget(t, f.link(), f.cli())
	writeFile(t, f.config(), "custom settings\n", 0o600)
	f.mark(t, "custom-config")
	f.mark(t, "idle")
	if out, err := f.run("", "make", "setup"); err != nil {
		t.Fatalf("rerun: %v\n%s", err, out)
	}
	f.contents(t, f.config(), "custom settings\n")
	f.contents(t, filepath.Join(f.app(), "signing-identity"), macFixtureIdentity+"\n")
	f.linkTarget(t, f.link(), f.cli())
	f.noCalls(t, "security import", "signing -\n", "provider probe\n", "xcodebuild ", "xcrun tool metal\n", "xcrun tool metallib\n")
}

func TestMacSetupAcceptsXcodeResourceBundleLayout(t *testing.T) {
	f := newMacSetupFixture(t)
	f.mark(t, "trusted-identity")
	f.mark(t, "xcode-layout")
	if out, err := f.run("", "make", "setup"); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	f.contents(t, filepath.Join(f.app(), "Contents/Resources/CantripApp_CantripApp.bundle/Contents/Resources/EdgeGlow.metal"), "shader fixture\n")
}

func TestMacSetupCreatesSigningIdentityWithConsent(t *testing.T) {
	f := newMacSetupFixture(t)
	f.mark(t, "no-identity")
	f.mark(t, "consent-import")
	if out, err := f.run("yes\n", "make", "setup"); err != nil {
		t.Fatalf("setup: %v\n%s", err, out)
	}
	f.contents(t, filepath.Join(f.home, "marks/imported-identity"), "")
	f.contents(t, filepath.Join(f.app(), "signing-identity"), macFixtureIdentity+"\n")
	if calls := f.calls(t); !strings.Contains(calls, "launch app\n") {
		t.Fatalf("setup did not launch the app:\n%s", calls)
	}
	f.noCalls(t, "signing -\n", "provider probe\n")
}

func TestMacUpdateGuardsReplacementAndReusesSigningIdentity(t *testing.T) {
	for _, tc := range []struct{ marker, reached, refused string }{
		{"clt-only", "", ""},
		{"listening", "status phase listening\n", "pull checkout\n"},
		{"preview", "status phase preview\n", "pull checkout\n"},
		{"unreachable", "status unavailable\n", "pull checkout\n"},
		{"foreign-daemon", "status phase idle\n", "pull checkout\n"},
		{"unknown-phase", "status phase unknown-phase\n", "pull checkout\n"},
		{"quit-fails", "osascript ", ""},
		{"became-busy", "status phase transcribing\n", ""},
		{"relaunch", "status phase pasting\n", ""},
		{"failed-build", "build failure\n", "signing "},
		{"missing-shader", "cmp ", "signing "},
		{"failed-sign", "signing failure\n", ""},
		{"failed-prepare", "prepare failure\n", ""},
		{"failed-move", "replacement failure with CLI link\n", ""},
		{"no-identity", "security find-identity ", "pull checkout\n"},
		{"wrong-identity", "codesign ", "pull checkout\n"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			f := newMacSetupFixture(t)
			f.previousApp(t)
			f.symlink(t, f.cli(), f.link())
			f.mark(t, "idle")
			f.mark(t, tc.marker)
			switch tc.marker {
			case "no-identity":
				writeFile(t, filepath.Join(f.app(), "signing-identity"), "-\n", 0o600)
			case "wrong-identity":
				writeFile(t, filepath.Join(f.app(), "signing-identity"), strings.Repeat("F", 40)+"\n", 0o600)
			case "failed-build":
				f.mark(t, "clt-only")
			}
			out, err := f.run("yes\n", "bash", "scripts/update.sh")
			if tc.marker == "clt-only" {
				if err != nil {
					t.Fatalf("update: %v\n%s", err, out)
				}
				f.contents(t, f.executable(), "new app\n")
				f.contents(t, filepath.Join(f.app(), "signing-identity"), macFixtureIdentity+"\n")
				f.contents(t, filepath.Join(f.home, "marks/quit"), "")
				if calls := f.calls(t); !strings.Contains(calls, "pull checkout\n") || !strings.Contains(calls, "launch app\n") {
					t.Fatalf("update did not pull and launch:\n%s", calls)
				}
				f.noCalls(t, "xcodebuild ", "xcrun tool metal\n", "xcrun tool metallib\n")
			} else {
				if err == nil {
					t.Fatalf("unsafe update succeeded:\n%s", out)
				}
				f.contents(t, f.executable(), "old app\n")
				if calls := f.calls(t); !strings.Contains(calls, tc.reached) {
					t.Fatalf("did not reach %q:\n%s", tc.reached, calls)
				}
				f.noCalls(t, tc.refused, "open ")
				if tc.marker == "failed-build" && !strings.Contains(out, "fixture-swift-build-error") {
					t.Fatalf("update hid the Swift build diagnostic:\n%s", out)
				}
				if tc.marker != "failed-move" {
					f.noCalls(t, "move installed app\n")
				}
				if tc.marker != "quit-fails" && tc.marker != "relaunch" && tc.marker != "failed-move" {
					f.noCalls(t, "osascript ")
				}
			}
			f.linkTarget(t, f.link(), f.cli())
			f.noCalls(t, "security import", "signing -\n", "provider probe\n")
			assertMissing(t, f.config())
		})
	}
}

func TestMacSetupPreparesCLILinkBeforeQuitting(t *testing.T) {
	for _, marker := range []string{"parent-file", "dangling-parent", "failed-link", "failed-move"} {
		t.Run(marker, func(t *testing.T) {
			f := newMacSetupFixture(t)
			f.previousApp(t)
			f.mark(t, "idle")
			parent := filepath.Dir(f.link())
			switch marker {
			case "parent-file":
				writeFile(t, parent, "not a directory\n", 0o600)
			case "dangling-parent":
				f.symlink(t, "missing directory", parent)
			default:
				f.mark(t, marker)
			}
			if out, err := f.run("", "make", "setup"); err == nil {
				t.Fatalf("unsafe setup succeeded:\n%s", out)
			}
			switch marker {
			case "parent-file":
				f.contents(t, parent, "not a directory\n")
			case "dangling-parent":
				f.linkTarget(t, parent, "missing directory")
			case "failed-link", "failed-move":
				want := "link failure\n"
				if marker == "failed-move" {
					want = "replacement failure with CLI link\n"
				}
				if calls := f.calls(t); !strings.Contains(calls, want) {
					t.Fatalf("did not reach %q:\n%s", want, calls)
				}
				assertMissing(t, f.link())
			}
			if marker == "parent-file" || marker == "dangling-parent" {
				f.noCalls(t, "go ", "ln ")
			}
			if marker != "failed-move" {
				f.noCalls(t, "osascript ", "move installed app\n")
				assertMissing(t, f.config())
			}
			f.noCalls(t, "open ", "provider probe\n")
			f.contents(t, f.executable(), "old app\n")
		})
	}
}

func TestMacBundleNoArgumentsGuardsLegacyUpdateAndLeavesLaunchToCaller(t *testing.T) {
	for _, tc := range []struct{ marker, reached string }{
		{"clt-only", ""},
		{"listening", "status phase listening\n"},
		{"became-busy", "status phase transcribing\n"},
		{"no-install", ""},
		{"no-identity", "security find-identity "},
	} {
		marker := tc.marker
		t.Run(marker, func(t *testing.T) {
			f := newMacSetupFixture(t)
			if marker != "no-install" {
				f.previousApp(t)
				f.mark(t, "idle")
			}
			f.mark(t, marker)
			// Model the pre-pull caller's no-argument invocation and launch ownership.
			if out, err := f.run("yes\n", "bash", "-ec", `./macos/scripts/bundle.sh; open "$PWD/macos/build/Cantrip.app"`); marker == "clt-only" {
				if err != nil {
					t.Fatalf("legacy update: %v\n%s", err, out)
				}
				f.contents(t, f.executable(), "new app\n")
				f.contents(t, filepath.Join(f.app(), "signing-identity"), macFixtureIdentity+"\n")
				f.contents(t, filepath.Join(f.home, "marks/quit"), "")
				if count := strings.Count(f.calls(t), "launch app\n"); count != 1 {
					t.Fatalf("legacy update launched the app %d times", count)
				}
				f.linkTarget(t, f.link(), f.cli())
				f.noCalls(t, "xcodebuild ", "xcrun tool metal\n", "xcrun tool metallib\n")
			} else {
				if err == nil {
					t.Fatalf("unsafe legacy update succeeded:\n%s", out)
				}
				if marker == "no-install" {
					assertMissing(t, f.app())
				} else {
					f.contents(t, f.executable(), "old app\n")
				}
				if marker != "became-busy" {
					f.noCalls(t, "go ")
				}
				if calls := f.calls(t); !strings.Contains(calls, tc.reached) {
					t.Fatalf("did not reach %q:\n%s", tc.reached, calls)
				}
				f.noCalls(t, "open ", "osascript ", "move installed app\n")
				assertMissing(t, f.link())
			}
			f.noCalls(t, "security import", "signing -\n", "provider probe\n")
			assertMissing(t, f.config())
		})
	}
}

func TestCheckMacDoesNotInstallOrDiscoverIdentity(t *testing.T) {
	f := newMacSetupFixture(t)
	appFile := filepath.Join(f.app(), "Contents/keep")
	writeFile(t, appFile, "old app\n", 0o600)
	f.symlink(t, "original link", f.link())
	if out, err := f.run("", "make", "check-mac"); err != nil {
		t.Fatalf("check-mac: %v\n%s", err, out)
	}
	f.contents(t, appFile, "old app\n")
	f.linkTarget(t, f.link(), "original link")
	f.noCalls(t, "security ", "open ", "osascript ", "provider probe\n")
	calls := f.calls(t)
	for _, want := range []string{"swift test ", "signing -\n", "compile metal\n", "xcrun tool metallib\n"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing check: %s", want)
		}
	}
}

type macSetupFixture struct{ home, work, tools string }

func newMacSetupFixture(t *testing.T) macSetupFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := macSetupFixture{home: filepath.Join(root, "home"), work: filepath.Join(root, "persistent checkout"), tools: filepath.Join(root, "tools")}
	repo := filepath.Join("..", "..")
	for _, path := range []string{"Makefile", "LICENSE", "THIRD_PARTY_NOTICES.md", "scripts/linux.sh", "scripts/update.sh", "macos/scripts/setup.sh", "macos/scripts/bundle.sh", "macos/scripts/make-signing-cert.sh", "macos/Resources/Cantrip.icns"} {
		data, err := os.ReadFile(filepath.Join(repo, path))
		if err != nil {
			t.Fatal(err)
		}
		if path == "macos/scripts/make-signing-cert.sh" {
			const appleOpenSSL = "/usr/bin/openssl"
			if strings.Count(string(data), appleOpenSSL) != 1 {
				t.Fatal("cannot redirect Apple OpenSSL to fixture")
			}
			data = []byte(strings.Replace(string(data), appleOpenSSL, "openssl", 1))
		}
		writeFile(t, filepath.Join(f.work, path), string(data), 0o755)
	}
	writeFile(t, filepath.Join(f.work, "macos/Sources/CantripApp/EdgeGlow.metal"), "shader fixture\n", 0o644)
	if err := os.MkdirAll(filepath.Join(f.home, "CLT SDKs", "MacOSX.sdk"), 0o755); err != nil {
		t.Fatal(err)
	}
	stub := macToolStub(t)
	for _, name := range strings.Fields("bash awk cat chmod cmp cp dirname env find grep jq ln make mkdir mktemp mv readlink rm shasum touch") {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		dir := f.tools
		switch name {
		case "cmp", "find", "ln", "mv":
			// Multicall binaries dispatch on the invoked basename.
			dir = filepath.Join(dir, "real")
		}
		f.symlink(t, path, filepath.Join(dir, name))
	}
	for _, name := range strings.Fields("cmp codesign find git go ln mv open openssl osascript pgrep ps security sleep stat swift sw_vers uname xcodebuild xcrun") {
		f.symlink(t, stub, filepath.Join(f.tools, name))
	}
	return f
}

func (f macSetupFixture) run(input, program string, args ...string) (string, error) {
	cmd := exec.Command(filepath.Join(f.tools, program), args...)
	cmd.Dir = f.work
	cmd.Env = []string{"HOME=" + f.home, "PATH=" + f.tools, "TMPDIR=" + f.home, "XDG_RUNTIME_DIR=" + filepath.Join(f.home, "runtime")}
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f macSetupFixture) mark(t *testing.T, marker string) {
	t.Helper()
	if marker != "" {
		writeFile(t, filepath.Join(f.home, "marks", marker), "", 0o600)
	}
}

func (f macSetupFixture) app() string { return filepath.Join(f.work, "macos/build/Cantrip.app") }
func (f macSetupFixture) executable() string {
	return filepath.Join(f.app(), "Contents/MacOS/CantripApp")
}
func (f macSetupFixture) cli() string    { return filepath.Join(f.app(), "Contents/MacOS/cantrip") }
func (f macSetupFixture) link() string   { return filepath.Join(f.home, ".local/bin/cantrip") }
func (f macSetupFixture) config() string { return filepath.Join(f.home, ".config/cantrip/config.toml") }

func (f macSetupFixture) previousApp(t *testing.T) {
	t.Helper()
	stub, err := os.ReadFile(filepath.Join(f.tools, "go"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.cli(), string(stub), 0o755)
	writeFile(t, f.executable(), "old app\n", 0o755)
	writeFile(t, filepath.Join(f.app(), "signing-identity"), macFixtureIdentity+"\n", 0o600)
}

func (f macSetupFixture) linkTarget(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.Readlink(path); err != nil || got != want {
		t.Fatalf("%s points to %q, want %q: %v", path, got, want, err)
	}
}

func (f macSetupFixture) symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func (f macSetupFixture) contents(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, want %q: %v", path, got, want, err)
	}
}

func (f macSetupFixture) calls(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (f macSetupFixture) noCalls(t *testing.T, names ...string) {
	t.Helper()
	calls := f.calls(t)
	for _, name := range names {
		if name != "" && strings.Contains("\n"+calls, "\n"+name) {
			t.Errorf("called %s:\n%s", name, calls)
		}
	}
}
