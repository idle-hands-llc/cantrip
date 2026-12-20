package releaselint

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReleaseWorkflowCredentialGate(t *testing.T) {
	dir := filepath.Join("..", "..", ".github", "workflows")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	job := regexp.MustCompile(`(?m)^  ([a-zA-Z0-9_-]+):\s*(?:#.*)?$`)
	jobLevel := regexp.MustCompile(`(?m)^  \S`)
	environment := regexp.MustCompile(`(?im)\benvironment["']?\s*:\s*(?:\{\s*name\s*:\s*|\n\s+name\s*:\s*)?["']?(release\b|\$\{\{)`)
	secret := regexp.MustCompile(`(?i)\brelease_(?:developer_id_[a-z_]+|notary_[a-z_]+|(?:tap|aur)_ssh_key)\b`)
	action := regexp.MustCompile(`(?im)\buses["']?\s*:\s*["']?([^\s"'#}]+)`)
	checkout := regexp.MustCompile(`^actions/checkout@[a-f0-9]{40}$`)
	// The hosted macOS runner has no Go on its PATH.
	setupGo := regexp.MustCompile(`^actions/setup-go@[a-f0-9]{40}$`)
	// The credential-free Arch build hands its package to the signing job as an artifact.
	upload := regexp.MustCompile(`^actions/upload-artifact@[a-f0-9]{40}$`)
	needs := regexp.MustCompile(`(?m)^    needs:\s*(?:preflight|\[\s*(?:[\w-]+\s*,\s*)*preflight\s*(?:,\s*[\w-]+\s*)*\])\s*$`)
	jobIf := regexp.MustCompile(`(?m)^    if:`)
	// Any mention fails closed: quoting or a different spelling must not hide write access.
	write := regexp.MustCompile(`(?i)\bwrite\b`)
	comment := regexp.MustCompile(`(?m)^[ \t]*#.*$`)
	// The job that uploads the package for the signing job must hold no credentials at all.
	anySecret := regexp.MustCompile(`(?i)\bsecrets\b`)

	releaseFound := false
	for _, file := range files {
		name := file.Name()
		if ext := filepath.Ext(name); ext != ".yml" && ext != ".yaml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		// A commented-out step or gate must not satisfy the checks below.
		text := comment.ReplaceAllString(string(data), "")
		if name != "release.yml" {
			if environment.MatchString(text) || secret.MatchString(text) {
				t.Errorf("%s references the release environment or its credentials", name)
			}
			continue
		}

		releaseFound = true
		checksOut := false
		for _, use := range action.FindAllStringSubmatch(text, -1) {
			checksOut = checksOut || checkout.MatchString(use[1])
		}
		if !checksOut {
			t.Error("release.yml must check out the reviewed commit")
		}
		header, jobs, ok := strings.Cut(text, "\njobs:\n")
		if !ok {
			t.Fatal("release.yml has no jobs")
		}
		if action.MatchString(header) {
			t.Error("release.yml uses an action outside its jobs")
		}
		gated, preflight, uploads := 0, false, false
		bodies := job.Split(jobs, -1)
		// Every job must be one this test reads; anything else could hide an unchecked action.
		if strings.TrimSpace(bodies[0]) != "" || len(jobLevel.FindAllString(jobs, -1)) != len(bodies)-1 {
			t.Error("release.yml has a job key this test cannot read")
		}
		for i, match := range job.FindAllStringSubmatch(jobs, -1) {
			name, body := match[1], bodies[i+1]
			if name == "preflight" {
				preflight = true
				if environment.MatchString(body) || secret.MatchString(body) || write.MatchString(body) {
					t.Error("preflight must not have release credentials or write access")
				}
			}
			gate := environment.FindStringSubmatch(body)
			for _, use := range action.FindAllStringSubmatch(body, -1) {
				if !checkout.MatchString(use[1]) && !setupGo.MatchString(use[1]) && (gate != nil || !upload.MatchString(use[1])) {
					t.Errorf("%s uses %q: only SHA-pinned actions/checkout and actions/setup-go, or actions/upload-artifact in a job without release access", name, use[1])
				}
				if upload.MatchString(use[1]) {
					uploads = true
					if anySecret.MatchString(body) || write.MatchString(body) {
						t.Errorf("%s uploads an artifact for the signing job, so it must have no secrets or write access", name)
					}
				}
			}
			if gate != nil {
				gated++
				if !strings.EqualFold(gate[1], "release") || !needs.MatchString(body) || jobIf.MatchString(body) {
					t.Errorf("%s must run only after successful preflight", name)
				}
			} else if secret.MatchString(body) || write.MatchString(body) {
				t.Errorf("%s has release access without the environment gate", name)
			}
		}
		if uploads && anySecret.MatchString(header) {
			t.Error("release.yml exposes secrets to every job, including the upload job")
		}
		if !preflight || gated != 1 || write.MatchString(header) || secret.MatchString(header) || environment.MatchString(header) {
			t.Error("release.yml must have a read-only preflight and exactly one release-gated job")
		}
	}
	if !releaseFound {
		t.Error("release.yml not found")
	}
}

func TestPRTitleShape(t *testing.T) {
	script, err := filepath.Abs("../../scripts/pr-title.sh")
	if err != nil {
		t.Fatal(err)
	}
	for title, accepted := range map[string]bool{
		"feat: add API support":             true,
		"fix(config): reject stale input":   true,
		"chore(packaging): 123 cleanup":     true,
		"feat(api)!: remove legacy support": true,
		"Add API support":                   false,
		"feat: Add API support":             false,
		"feature: add API support":          false,
		"feat(a(b))!: nested scope":         false,
		"feat()!: empty scope":              false,
		"feat:no space":                     false,
	} {
		out, err := run(t, t.TempDir(), []string{"TITLE=" + title}, "bash", script)
		if (err == nil) != accepted {
			t.Errorf("%q accepted = %v, want %v\n%s", title, err == nil, accepted, out)
		}
	}
}
