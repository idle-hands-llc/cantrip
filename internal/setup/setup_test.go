package setup_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/idle-hands-llc/cantrip/internal/asr"
	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/install"
	"github.com/idle-hands-llc/cantrip/internal/platform"
	"github.com/idle-hands-llc/cantrip/internal/setup"
)

func TestSetupPreparePreservesRecognitionDefaultsAndExistingRoutes(t *testing.T) {
	for _, key := range []string{
		"CANTRIP_CONFIG", "CANTRIP_ENDPOINT", "CANTRIP_MODEL",
		"CANTRIP_HOTKEY", "CANTRIP_LANGUAGE", "CANTRIP_GLOW_TARGET", "CANTRIP_GLOW_STYLE", "CANTRIP_PASTE_MODE",
		"CANTRIP_ASR_MODE", "CANTRIP_ASR_PREFER",
		"CANTRIP_LOCAL_ENDPOINT", "CANTRIP_LOCAL_MODEL",
		"CANTRIP_REMOTE_ENDPOINT", "CANTRIP_REMOTE_MODEL",
	} {
		t.Setenv(key, "")
	}
	const remote = "https://recognizer.example/v1/audio/transcriptions"
	autoRoutes := []string{"local", "remote"}
	if platform.DefaultASRPrefer() == "remote" {
		slices.Reverse(autoRoutes)
	}
	for _, tc := range []struct {
		name, original, mode string
		routes               []string
	}{
		{name: "fresh", mode: "local", routes: []string{"local"}},
		{name: "implicit auto", original: "endpoint = '" + remote + "'\n", mode: "auto", routes: autoRoutes},
		{name: "explicit remote", original: "[asr]\nmode = 'remote'\nremote_endpoint = '" + remote + "'\n", mode: "remote", routes: []string{"remote"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HOME", root)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
			path := config.DefaultConfigPath()
			if tc.original != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.original), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			store := setup.Store{Path: filepath.Join(config.StateDir(), "setup.json"), Policy: setup.Policy{Needed: 1, MinimumCompatible: 1}}
			if _, err := store.Dispatch("setup", []string{"--prepare"}, nil, nil); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.EffectiveASRMode() != tc.mode || len(cfg.Vocabulary) != 0 || cfg.PostProcess.Enabled {
				t.Fatalf("mode %q, vocabulary %v, cleanup %v; want %q, empty, disabled", cfg.EffectiveASRMode(), cfg.Vocabulary, cfg.PostProcess.Enabled, tc.mode)
			}
			var routes []string
			for _, target := range asr.ResolveTargets(cfg) {
				routes = append(routes, target.Kind)
				if target.Kind == "remote" && target.Endpoint != remote {
					t.Fatalf("remote target = %q, want %q", target.Endpoint, remote)
				}
			}
			if !slices.Equal(routes, tc.routes) {
				t.Fatalf("routes = %v, want %v", routes, tc.routes)
			}
			if tc.original != "" {
				if got, err := os.ReadFile(path); err != nil || string(got) != tc.original {
					t.Fatalf("setup changed the existing config: %v", err)
				}
			}
		})
	}
}

func TestSetupResumesAndKeepsOptionalDecline(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "config.toml")
	store := setup.Store{Path: filepath.Join(root, "state", "setup.json"), Policy: setup.Policy{
		Needed: 1, MinimumCompatible: 1,
		Steps: []setup.Step{{ID: "permissions"}, {ID: "model"}, {ID: "login", Optional: true}},
	}}
	want := func(kind setup.Kind, next string, version uint) {
		t.Helper()
		st, err := store.Status()
		if err != nil || st.Kind != kind || st.NextStep != next || st.RecordedVersion != version {
			t.Fatalf("setup status: %+v, %v; want %s, next %q, version %d", st, err, kind, next, version)
		}
	}
	want(setup.NotStarted, "config", 0)
	if err := store.Prepare(cfg, install.Paths{}, false); err != nil {
		t.Fatal(err)
	}
	want(setup.Incomplete, "permissions", 0)
	if err := store.Record("permissions", setup.Declined); err == nil {
		t.Fatal("required permission could be declined")
	}
	if err := store.Record("permissions", setup.Completed); err != nil {
		t.Fatal(err)
	}
	// Reopen the store as the next invocation would.
	store = setup.Store{Path: store.Path, Policy: store.Policy}
	want(setup.Incomplete, "model", 0)
	if err := store.Record("model", setup.Completed); err != nil {
		t.Fatal(err)
	}
	want(setup.Incomplete, "login", 0)
	if err := store.Record("login", setup.Declined); err != nil {
		t.Fatal(err)
	}
	want(setup.Current, "", 1)
	if err := store.Prepare(cfg, install.Paths{}, false); err != nil {
		t.Fatal(err)
	}
	want(setup.Current, "", 1)
	if err := store.Prepare(cfg, install.Paths{}, true); err != nil {
		t.Fatal(err)
	}
	want(setup.Current, "login", 1)
	if err := store.Record("login", setup.NotApplicable); err != nil {
		t.Fatal(err)
	}
	want(setup.Current, "", 1)
}

func TestSetupPublishesVersionBeforePlatformActivation(t *testing.T) {
	root := t.TempDir()
	store := setup.Store{Path: filepath.Join(root, "setup.json"), Policy: setup.Policy{
		Needed: 1, MinimumCompatible: 1, TrackActivation: true, Steps: []setup.Step{{ID: "units"}},
	}}
	if err := store.Prepare(filepath.Join(root, "config.toml"), install.Paths{}, false); err != nil {
		t.Fatal(err)
	}
	if st, err := store.Start(); err != nil || st.CanRun || st.ActivationPending || st.RecordedVersion != 0 {
		t.Fatalf("before prerequisites: %+v, %v", st, err)
	}
	if err := store.Record("units", setup.Completed); err != nil {
		t.Fatal(err)
	}
	if st, err := store.Start(); err != nil || !st.CanRun || !st.ActivationPending || st.RecordedVersion != 1 {
		t.Fatalf("after prerequisites: %+v, %v", st, err)
	}
}

func TestSetupUpgradeDropsUnfinishedRepair(t *testing.T) {
	root := t.TempDir()
	path, cfg := filepath.Join(root, "setup.json"), filepath.Join(root, "config.toml")
	version := func(needed uint) setup.Store {
		return setup.Store{Path: path, Policy: setup.Policy{
			Needed: needed, MinimumCompatible: 1, TrackActivation: true, Steps: []setup.Step{{ID: "units"}},
		}}
	}
	finish := func(store setup.Store) setup.Status {
		t.Helper()
		if err := store.Prepare(cfg, install.Paths{}, true); err != nil {
			t.Fatal(err)
		}
		if err := store.Record("units", setup.Completed); err != nil {
			t.Fatal(err)
		}
		st, err := store.Status()
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	finish(version(1))
	var saved map[string]any
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &saved) != nil {
		t.Fatalf("read setup record: %v", err)
	}
	saved["activation_repair"] = true
	if data, err = json.Marshal(saved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := finish(version(2)); !st.ActivationPending || st.ActivationRepair {
		t.Fatalf("upgrade kept the old repair: %+v", st)
	}
}

func TestSetupVersionPolicy(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "config.toml")
	store := setup.Store{Path: filepath.Join(root, "setup.json"), Policy: setup.Policy{Needed: 2, MinimumCompatible: 1}}
	if err := store.Prepare(cfg, install.Paths{}, false); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                            string
		want                            setup.Kind
		needed, minimum                 uint
		runs, firstNotice, secondNotice bool
	}{
		{"current", setup.Current, 2, 1, true, false, false},
		{"compatible", setup.Compatible, 3, 1, true, true, false},
		{"different compatible version", setup.Compatible, 4, 1, true, true, false},
		{"incompatible", setup.Incompatible, 4, 3, false, true, true},
		{"newer", setup.Newer, 1, 1, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store.Policy = setup.Policy{Needed: tc.needed, MinimumCompatible: tc.minimum}
			for _, notice := range []bool{tc.firstNotice, tc.secondNotice} {
				st, err := store.Start()
				if err != nil || st.Kind != tc.want || st.RecordedVersion != 2 || st.NeededVersion != tc.needed || st.CanRun != tc.runs || st.Notify != notice {
					t.Fatalf("start: %+v, %v; want kind %s, can run %v, notify %v", st, err, tc.want, tc.runs, notice)
				}
			}
			if data, err := os.ReadFile(store.Path); err != nil || string(data) != string(original) {
				t.Fatalf("checking/acknowledging the version changed setup: %v\n%s", err, data)
			}
		})
	}
	store.Policy = setup.Policy{Needed: 3, MinimumCompatible: 1, Steps: []setup.Step{{ID: "new-requirement"}}}
	if err := store.Prepare(cfg, install.Paths{}, true); err != nil {
		t.Fatal(err)
	}
	if err := store.Record("new-requirement", setup.Completed); err != nil {
		t.Fatal(err)
	}
	if st, err := store.Status(); err != nil || st.Kind != setup.Current || st.RecordedVersion != 3 {
		t.Fatalf("accepted upgrade: %+v, %v", st, err)
	}
}
