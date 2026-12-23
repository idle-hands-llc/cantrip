package releaselint

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var fixtures = []struct{ tag, version, pkgver, build string }{
	{"v0.1.0", "0.1.0", "0.1.0", "42"},
	{"v0.1.0-rc.1", "0.1.0-rc.1", "0.1.0rc1", "43"},
}

func releaseScripts(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs("../../scripts/release")
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func run(t *testing.T, dir string, env []string, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustRun(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	out, err := run(t, dir, env, name, args...)
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(out)
}

func put(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func requireText(t *testing.T, text, fragment string) {
	t.Helper()
	if !strings.Contains(text, fragment) {
		t.Errorf("missing %q in:\n%s", fragment, text)
	}
}

func TestPreflightReleaseTag(t *testing.T) {
	scripts := releaseScripts(t)
	changelog := filepath.Join(scripts, "testdata", "CHANGELOG.md")
	tools := t.TempDir()
	if err := os.Symlink(filepath.Join(scripts, "testdata", "gh"), filepath.Join(tools, "gh")); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	git := func(args ...string) string { return mustRun(t, repo, nil, "git", args...) }
	git("init", "-b", "main")
	git("config", "user.name", "Release Test")
	git("config", "user.email", "release@example.invalid")
	git("config", "commit.gpgsign", "false")
	git("config", "tag.gpgsign", "false")
	git("commit", "--allow-empty", "-m", "Initial commit")
	git("tag", "v0.0.1")
	git("tag", "vprevious")
	if err := os.MkdirAll(filepath.Join(repo, "scripts", "release"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(repo, "scripts", "release", "procedure.sh"), "changed\n")
	git("add", "scripts")
	git("commit", "-m", "Prepare release (#42)")
	commit := git("rev-parse", "HEAD")
	git("tag", "-a", "v0.1.0-rc.1", "-m", "candidate")
	git("tag", "v0.1.0")
	git("tag", "vgarbage")
	git("tag", "v9.9.9")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("switch", "-c", "off-main")
	git("commit", "--allow-empty", "-m", "Not merged")
	git("tag", "v0.2.0")

	for _, tc := range []struct{ tag, result, previous, changed, candidate string }{
		{"v0.1.0", "", "v0.1.0-rc.1", "no", "false"},
		{"v0.1.0-rc.1", "", "v0.0.1", "yes", "true"},
		{"vgarbage", "invalid release tag", "", "", ""},
		{"v0.2.0", "not on main", "", "", ""},
		{"v9.9.9", "missing changelog section", "", "", ""},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			git("switch", "--detach", tc.tag)
			summary, outputs := filepath.Join(t.TempDir(), "summary"), filepath.Join(t.TempDir(), "outputs")
			env := []string{"PATH=" + tools + ":" + os.Getenv("PATH"),
				"GITHUB_STEP_SUMMARY=" + summary, "GITHUB_OUTPUT=" + outputs, "GITHUB_REPOSITORY=example/project", "PR_COMMIT=" + commit}
			out, err := run(t, repo, env, "bash", filepath.Join(scripts, "preflight.sh"), tc.tag, changelog)
			if tc.result != "" {
				if err == nil {
					t.Fatal("preflight accepted a rejected tag")
				}
				requireText(t, out, tc.result)
				return
			}
			if err != nil {
				t.Fatalf("preflight: %v\n%s", err, out)
			}
			text := get(t, summary)
			for _, fragment := range []string{commit, tc.previous, "Release procedure changed: " + tc.changed} {
				requireText(t, text, fragment)
			}
			if strings.Contains(text, "#42") != (tc.candidate == "true") {
				t.Errorf("incorrect PRs in summary:\n%s", text)
			}
			requireText(t, get(t, outputs), "commit="+commit+"\n")
			requireText(t, get(t, outputs), "candidate="+tc.candidate+"\n")
		})
	}
}

// sourceFixture writes the archive GitHub serves for v0.1.0 if the tag names the checked-out commit.
func sourceFixture(t *testing.T) string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "source.tar.gz")
	mustRun(t, filepath.Join(releaseScripts(t), "../.."), nil, "bash", "-c",
		`git archive --prefix=cantrip-0.1.0/ HEAD | gzip -n > "$1"`, "bash", archive)
	return archive
}

// sourceEnv serves archive as the v0.1.0 source download and leaves git real.
func sourceEnv(t *testing.T, archive string) []string {
	t.Helper()
	tools := t.TempDir()
	if err := os.Symlink(filepath.Join(releaseScripts(t), "testdata", "curl"), filepath.Join(tools, "curl")); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + tools + ":" + os.Getenv("PATH"), "SOURCE_FIXTURE=" + archive}
}

// A tag moved after preflight must not change the source that the release builds and publishes.
func TestReleaseSourceMatchesCheckout(t *testing.T) {
	root := filepath.Join(releaseScripts(t), "../..")
	archive := sourceFixture(t)
	env := sourceEnv(t, archive)
	check := func() (string, error) {
		return run(t, root, env, "bash", "-c",
			`source scripts/release/common.sh && release_source_sha256 v0.1.0 "$1"`, "bash", t.TempDir())
	}
	out, err := check()
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(get(t, archive)))); err != nil || strings.TrimSpace(out) != want {
		t.Fatalf("matching archive: %v\n%s\nwant checksum %s", err, out, want)
	}
	// The same layout from another commit is what a moved tag serves.
	mustRun(t, t.TempDir(), nil, "bash", "-c", `git init -q &&
		git -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false -c core.hooksPath=/dev/null \
			commit -q --allow-empty -m moved &&
		git archive --prefix=cantrip-0.1.0/ HEAD | gzip -n > "$1"`, "bash", archive)
	if out, err := check(); err == nil || !strings.Contains(out, "source archive is from") {
		t.Fatalf("archive from another commit was accepted: %v\n%s", err, out)
	}
}

func TestPrepareAURMetadata(t *testing.T) {
	if os.Getenv("CANTRIP_TEST_RELEASE_ARCH") != "1" {
		t.Skip("set CANTRIP_TEST_RELEASE_ARCH=1 to run makepkg in the Arch container")
	}
	scripts := releaseScripts(t)
	dir := t.TempDir()
	archive, outputs := sourceFixture(t), filepath.Join(dir, "outputs")
	source := get(t, archive)
	env := append(sourceEnv(t, archive), "GITHUB_OUTPUT="+outputs)
	mustRun(t, dir, env, "bash", filepath.Join(scripts, "prepare-aur.sh"), "v0.1.0")
	values := map[string]string{}
	for _, line := range strings.Split(get(t, outputs), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = value
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
	if values["source_sha"] != digest {
		t.Fatalf("source checksum = %s, want %s", values["source_sha"], digest)
	}
	decode := func(key string) string {
		t.Helper()
		data, err := base64.StdEncoding.DecodeString(values[key])
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// A real zip checksum must not change the PKGBUILD used to generate .SRCINFO.
	root := filepath.Join(scripts, "../..")
	mustRun(t, root, nil, "bash", "packaging/render.sh", "v0.1.0", strings.Repeat("a", 64), digest, dir)
	if decode("pkgbuild") != get(t, filepath.Join(dir, "PKGBUILD")) {
		t.Error("prepared PKGBUILD differs from the final render")
	}
	metadata := decode("srcinfo")
	requireText(t, metadata, "pkgbase = cantrip")
	requireText(t, metadata, "pkgver = 0.1.0")
	requireText(t, metadata, "sha256sums = "+digest)
}

func TestMacBundleAbsoluteLegacyUpdateExcludesStaleSwiftResources(t *testing.T) {
	repo := filepath.Join(releaseScripts(t), "../..")
	// Use the physical path so the invocation and setup.sh's source path agree on macOS.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, tools := filepath.Join(root, "home"), filepath.Join(root, "tools")
	app := filepath.Join(root, "macos/build/Cantrip.app")
	const staleBundle = "FluidAudio_LuxTtsG2pResources.bundle"
	stale := filepath.Join(root, "macos/.build/release", staleBundle)
	for _, dir := range []string{tools, filepath.Join(home, "CLT SDKs/MacOSX.sdk"), filepath.Join(app, "Contents/MacOS"),
		filepath.Join(root, "macos/scripts"), filepath.Join(root, "macos/Sources/CantripApp"), stale} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"LICENSE", "THIRD_PARTY_NOTICES.md", "macos/scripts/bundle.sh", "macos/scripts/setup.sh", "macos/scripts/make-signing-cert.sh"} {
		put(t, filepath.Join(root, path), get(t, filepath.Join(repo, path)))
	}
	put(t, filepath.Join(root, "macos/Sources/CantripApp/EdgeGlow.metal"), "shader fixture\n")
	if err := os.MkdirAll(filepath.Join(root, "macos/Resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "macos/Resources/Cantrip.icns"), "icon fixture\n")
	put(t, filepath.Join(stale, "luxtts_en_us_lexicon.tsv.zz"), "stale resource\n")
	put(t, filepath.Join(app, "signing-identity"), "0123456789ABCDEF0123456789ABCDEF01234567\n")
	stub := filepath.Join(tools, "mac-tools")
	if err := os.WriteFile(stub, []byte(get(t, filepath.Join(repo, "scripts/testdata/mac-tools"))), 0o755); err != nil {
		t.Fatal(err)
	}
	oldCLI := filepath.Join(app, "Contents/MacOS/cantrip")
	for _, path := range append(strings.Fields("codesign git go open osascript pgrep security swift sw_vers uname xcrun"), oldCLI) {
		if !filepath.IsAbs(path) {
			path = filepath.Join(tools, path)
		}
		if err := os.Symlink(stub, path); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", filepath.Join(root, "macos/scripts/bundle.sh"))
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + home, "PATH=" + tools + ":" + os.Getenv("PATH"), "TMPDIR=" + home, "XDG_RUNTIME_DIR=" + home}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("legacy update: %v\n%s", err, out)
	}
	resources := filepath.Join(app, "Contents/Resources")
	if got := get(t, filepath.Join(resources, "CantripApp_CantripApp.bundle/EdgeGlow.metal")); got != "shader fixture\n" {
		t.Errorf("bundled shader = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(resources, staleBundle)); !os.IsNotExist(err) {
		t.Errorf("stale SwiftPM bundle must not be installed: stat error = %v", err)
	}
}

func TestReleaseBuildDryRun(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || os.Getenv("CANTRIP_TEST_RELEASE_MAC") != "1" {
		t.Skip("set CANTRIP_TEST_RELEASE_MAC=1 to build release fixtures on Apple Silicon")
	}
	scripts := releaseScripts(t)
	root := filepath.Join(scripts, "../..")
	dir := t.TempDir()
	for _, f := range fixtures {
		t.Run(f.tag, func(t *testing.T) {
			t.Cleanup(func() {
				for _, name := range []string{"Cantrip.app", "new"} {
					if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
						t.Error(err)
					}
				}
			})
			mustRun(t, root, nil, "bash", filepath.Join(scripts, "build.sh"), "--dry-run", f.tag, f.build, filepath.Join(scripts, "testdata", "CHANGELOG.md"), dir)
			asset := "Cantrip-" + f.version + "-arm64.zip"
			app := filepath.Join(dir, "Cantrip.app", "Contents")
			if _, err := os.Stat(filepath.Join(dir, asset)); err != nil {
				t.Fatal(err)
			}
			mustRun(t, dir, nil, "shasum", "-a", "256", "-c", asset+".sha256")
			mustRun(t, root, nil, "codesign", "--verify", "--deep", "--strict", filepath.Dir(app))
			info, err := os.Stat(filepath.Dir(app))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o005 != 0o005 {
				t.Errorf("bundle is not readable by other users: %v", info.Mode())
			}
			plist := filepath.Join(app, "Info.plist")
			for key, want := range map[string]string{"CFBundleShortVersionString": "0.1.0", "CFBundleVersion": f.build} {
				if got := mustRun(t, root, nil, "plutil", "-extract", key, "raw", "-o", "-", plist); got != want {
					t.Errorf("%s = %s, want %s", key, got, want)
				}
			}
			if got, want := mustRun(t, root, nil, filepath.Join(app, "MacOS", "cantrip"), "--version"), "cantrip "+f.version; got != want {
				t.Errorf("CLI version = %q, want %q", got, want)
			}
			for _, binary := range []string{"CantripApp", "cantrip"} {
				exe := filepath.Join(app, "MacOS", binary)
				if got := mustRun(t, root, nil, "lipo", "-archs", exe); got != "arm64" {
					t.Errorf("%s architecture = %s", binary, got)
				}
				entitlements := mustRun(t, root, nil, "codesign", "-d", "--entitlements", ":-", exe)
				if strings.Contains(entitlements, "com.apple.security.device.audio-input") != (binary == "CantripApp") {
					t.Errorf("wrong audio entitlement for %s: %s", binary, entitlements)
				}
			}
			extracted := t.TempDir()
			mustRun(t, dir, nil, "ditto", "-x", "-k", asset, extracted)
			for _, notice := range []string{"LICENSE", "THIRD_PARTY_NOTICES.md"} {
				mustRun(t, root, nil, "cmp", notice, filepath.Join(app, "Resources", notice))
				mustRun(t, root, nil, "cmp", notice, filepath.Join(extracted, "Cantrip.app", "Contents", "Resources", notice))
			}
			notes := get(t, filepath.Join(dir, "notes.md"))
			requireText(t, notes, "Initial Cantrip release.")
			requireText(t, notes, "### macOS")
			if strings.Contains(notes, "Not part of this release") || strings.Contains(notes, "An older release") {
				t.Errorf("notes include other versions: %s", notes)
			}
			cask := get(t, filepath.Join(dir, "cantrip.rb"))
			requireText(t, cask, `version "`+f.version+`"`)
			requireText(t, cask, "/"+asset+`"`)
			requireText(t, get(t, filepath.Join(dir, "PKGBUILD")), "pkgver="+f.pkgver+"\n")
		})
	}
}

func TestPublishReleaseOrder(t *testing.T) {
	scripts := releaseScripts(t)
	for _, tc := range []struct {
		name, tag, failure string
		want               []string
	}{
		{"stable", "v0.1.0", "", []string{"create", "upload", "download", "edit", "tap", "aur"}},
		{"upload failed", "v0.1.0", "FAIL_UPLOAD", []string{"create", "upload"}},
		{"download failed checksum", "v0.1.0", "CORRUPT_DOWNLOAD", []string{"create", "upload", "download"}},
		{"tap push failed", "v0.1.0", "FAIL_TAP_PUSH", []string{"create", "upload", "download", "edit", "tap"}},
		{"stable without AUR key", "v0.1.0", "NO_AUR_KEY", []string{"create", "upload", "download", "edit", "tap"}},
		{"candidate", "v0.1.0-rc.1", "", []string{"create"}},
		{"stable tag moved", "v0.1.0", "MOVED_TAG", nil},
		{"candidate tag moved", "v0.1.0-rc.1", "MOVED_TAG", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			asset := "Cantrip-" + tc.tag[1:] + "-arm64.zip"
			var pkg string
			for _, f := range fixtures {
				if f.tag == tc.tag {
					pkg = "cantrip-" + f.pkgver + "-1-x86_64.pkg.tar.zst"
				}
			}
			for name, content := range map[string]string{asset: "Pretend signed and stapled ZIP\n", pkg: "Pretend Arch package\n"} {
				put(t, filepath.Join(dir, name), content)
				put(t, filepath.Join(dir, name+".sha256"), fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(content)), name))
			}
			for _, file := range []string{"notes.md", "cantrip.rb", "PKGBUILD", "cantrip.install", ".SRCINFO"} {
				put(t, filepath.Join(dir, file), file+" fixture\n")
			}
			tagMoved := tc.failure == "MOVED_TAG"
			approvedCommit := strings.Repeat("a", 40)
			remoteCommit := approvedCommit
			if tagMoved {
				remoteCommit = strings.Repeat("b", 40)
			}
			ref := "refs/tags/" + tc.tag
			remoteRefs := fmt.Sprintf("%s\t%s\n", remoteCommit, ref)
			if tc.tag != "v0.1.0" {
				// Annotated tags advertise both the tag object and its peeled target.
				remoteRefs = fmt.Sprintf("%s\t%s\n%s\t%s^{}\n", strings.Repeat("c", 40), ref, remoteCommit, ref)
			}
			log := filepath.Join(dir, "commands")
			env := []string{"PATH=" + filepath.Join(scripts, "testdata") + ":" + os.Getenv("PATH"), "RELEASE_FIXTURE=" + dir, "COMMAND_LOG=" + log,
				"APPROVED_COMMIT=" + approvedCommit, "REMOTE_TAG_REFS=" + remoteRefs, "RELEASE_FIXTURE_TAG=" + tc.tag}
			mustRun(t, dir, env, "bash", filepath.Join(scripts, "publish.sh"), "--dry-run", tc.tag, dir)
			if _, err := os.Stat(log); !os.IsNotExist(err) {
				t.Fatalf("dry run invoked a publishing tool: %v", err)
			}
			// Without an AUR account the release environment has no AUR key; stable still publishes.
			skipAUR := tc.failure == "NO_AUR_KEY"
			fails := tc.failure != "" && !skipAUR
			if tc.tag == "v0.1.0" {
				aurKey := "fake"
				if skipAUR {
					aurKey = ""
				}
				env = append(env, "RELEASE_TAP_SSH_KEY=fake", "RELEASE_AUR_SSH_KEY="+aurKey)
			}
			if fails && !tagMoved {
				env = append(env, tc.failure+"=1")
			}
			out, err := run(t, dir, env, "bash", filepath.Join(scripts, "publish.sh"), tc.tag, dir)
			if (err != nil) != fails {
				t.Fatalf("publish: %v\n%s", err, out)
			}
			if skipAUR {
				requireText(t, out, "Skipped the AUR")
			}
			var ops []string
			logText := get(t, log)
			for _, line := range strings.Split(strings.TrimSpace(logText), "\n") {
				fields := strings.Fields(line)
				if len(fields) < 3 || (fields[0] != "gh" && fields[0] != "git") {
					t.Fatalf("unexpected fake tool log: %q", line)
				}
				ops = append(ops, fields[2])
			}
			want := append([]string{"resolve"}, tc.want...)
			if strings.Join(ops, " ") != strings.Join(want, " ") {
				t.Errorf("publish order: %v, want %v\n%s", ops, want, logText)
			}
			if tagMoved {
				for _, detail := range []string{"remote tag", tc.tag, remoteCommit, approvedCommit} {
					requireText(t, out, detail)
				}
			}
			if !fails {
				// Both paths attach the channel files; on stable they let a failed tap or AUR push be finished by hand.
				attach, attachments := "gh release create", []string{"--prerelease", asset, asset + ".sha256", pkg, pkg + ".sha256", "cantrip.rb", "PKGBUILD", "cantrip.install"}
				if tc.tag == "v0.1.0" {
					attach, attachments = "gh release upload", []string{asset, asset + ".sha256", pkg, pkg + ".sha256", "cantrip.rb", "PKGBUILD", ".SRCINFO", "cantrip.install"}
				}
				args := map[string]bool{}
				for _, entry := range strings.Split(logText, "\n") {
					if strings.HasPrefix(entry, attach+" ") {
						for _, field := range strings.Fields(entry) {
							args[filepath.Base(field)] = true
						}
					}
				}
				for _, attachment := range attachments {
					if !args[attachment] {
						t.Errorf("%s does not attach %s:\n%s", attach, attachment, logText)
					}
				}
			}
		})
	}
}
