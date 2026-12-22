// Package setup owns the per-user setup record and decides whether dictation may start.
package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/idle-hands-llc/cantrip/internal/config"
	"github.com/idle-hands-llc/cantrip/internal/install"
)

type Kind string

const (
	NotStarted   Kind = "not_started"
	Incomplete   Kind = "incomplete"
	Current      Kind = "current"
	Compatible   Kind = "older_compatible"
	Incompatible Kind = "older_incompatible"
	Newer        Kind = "newer"
)

type Outcome string

const (
	Completed     Outcome = "completed"
	Declined      Outcome = "declined"
	NotApplicable Outcome = "not_applicable"
)

type Step struct {
	ID       string `json:"id"`
	Optional bool   `json:"optional"`
}

func (s Step) accepts(outcome Outcome) bool {
	return outcome == Completed || (s.Optional && (outcome == Declined || outcome == NotApplicable))
}

type Policy struct {
	Needed            uint
	MinimumCompatible uint
	Steps             []Step // In execution order, after the common config step.
	TrackActivation   bool   // Platform verifies activation only after serve can run.
}

type Status struct {
	Kind              Kind               `json:"kind"`
	RecordedVersion   uint               `json:"recorded_version"`
	NeededVersion     uint               `json:"needed_version"`
	CanRun            bool               `json:"can_run"`
	Incompatible      bool               `json:"incompatible"`
	NextStep          string             `json:"next_step"`
	Steps             []Step             `json:"steps"`
	Outcomes          map[string]Outcome `json:"outcomes"`
	ActivationPending bool               `json:"activation_pending,omitempty"`
	ActivationLua     bool               `json:"activation_lua,omitempty"`
	ActivationRepair  bool               `json:"activation_repair,omitempty"`
	DofilePending     string             `json:"dofile_pending,omitempty"`
	BarAttempt        string             `json:"bar_attempt,omitempty"`
	Notify            bool               `json:"notify"`
	Message           string             `json:"message,omitempty"`
}

type record struct {
	Version           uint               `json:"version"`
	WorkingVersion    uint               `json:"working_version"`
	Outcomes          map[string]Outcome `json:"outcomes"`
	ActivationPending bool               `json:"activation_pending,omitempty"`
	ActivationLua     bool               `json:"activation_lua,omitempty"`
	ActivationRepair  bool               `json:"activation_repair,omitempty"`
	DofilePending     string             `json:"dofile_pending,omitempty"`
	BarAttempt        string             `json:"bar_attempt,omitempty"`
}

type Store struct {
	Path   string
	Policy Policy
}

// Lifecycle supplies the ordered platform steps and their UI/side effects. Setup
// calls Store.Prepare after any read-only preflight and Store.Record after each
// platform step. Remove undoes only platform side effects; CLI dispatch clears
// shared state after it succeeds. Restart is called only after the idle check.
type Lifecycle interface {
	Steps() []Step
	Setup(store Store, paths install.Paths, explicit bool) error
	Remove(store Store, paths install.Paths) error
	Restart(paths install.Paths) error
}

const configStep = "config"

func (s Store) steps() []Step {
	return append([]Step{{ID: configStep}}, s.Policy.Steps...)
}

func (s Store) read() (record, error) {
	var r record
	data, err := os.ReadFile(s.Path)
	if err == nil {
		err = json.Unmarshal(data, &r)
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return record{}, fmt.Errorf("read setup state: %w", err)
	}
	if r.Outcomes == nil {
		r.Outcomes = make(map[string]Outcome)
	}
	return r, nil
}

func (s Store) status(r record) Status {
	st := Status{RecordedVersion: r.Version, NeededVersion: s.Policy.Needed, Steps: s.steps(), Outcomes: r.Outcomes,
		ActivationPending: s.Policy.TrackActivation && r.Version == s.Policy.Needed && r.ActivationPending,
		ActivationLua:     s.Policy.TrackActivation && r.ActivationLua,
		ActivationRepair:  s.Policy.TrackActivation && r.ActivationRepair,
		DofilePending:     r.DofilePending, BarAttempt: r.BarAttempt}
	for _, step := range st.Steps {
		if !step.accepts(r.Outcomes[step.ID]) {
			st.NextStep = step.ID
			break
		}
	}
	switch {
	case r.Version > s.Policy.Needed || r.WorkingVersion > s.Policy.Needed:
		st.Kind, st.CanRun = Newer, r.Version >= s.Policy.MinimumCompatible
		st.Message = "setup state is from a newer Cantrip version; it was not changed"
	case r.Version == 0 && r.WorkingVersion == 0:
		st.Kind = NotStarted
		st.Message = "first-run setup is required; run cantrip setup"
	case r.Version == 0:
		st.Kind = Incomplete
		st.Message = "first-run setup is incomplete; run cantrip setup"
	case r.Version < s.Policy.MinimumCompatible:
		st.Kind, st.Incompatible = Incompatible, true
		st.Message = "setup is incompatible; run cantrip setup before starting dictation"
	case r.Version < s.Policy.Needed:
		st.Kind, st.CanRun = Compatible, true
		st.Message = "setup changes are available; run cantrip setup to apply them"
	default:
		st.Kind, st.CanRun = Current, true
	}
	return st
}

func (s Store) Status() (Status, error) {
	r, err := s.read()
	return s.status(r), err
}

// Start claims a one-time compatible-upgrade or downgrade notice. It never
// updates the setup record itself, and stopped starts always notify.
func (s Store) Start() (Status, error) {
	st, err := s.Status()
	if err != nil {
		return st, err
	}
	st.Notify = !st.CanRun
	if st.CanRun && (st.Kind == Compatible || st.Kind == Newer) {
		path := filepath.Join(filepath.Dir(s.Path), fmt.Sprintf(".setup-notice-%s-%d", st.Kind, st.NeededVersion))
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			return st, nil
		}
		// Notification bookkeeping must not stop an otherwise compatible daemon.
		st.Notify = true
		if err == nil {
			_ = file.Close()
		}
	}
	return st, nil
}

// Prepare starts or resumes setup, creating the local-only config before any
// platform step. An explicit request can reconsider declined optional steps.
func (s Store) Prepare(configPath string, paths install.Paths, explicit bool) error {
	r, err := s.read()
	if err != nil {
		return err
	}
	if st := s.status(r); st.Kind == Newer {
		return errors.New(st.Message)
	}
	if err := config.EnsureLocalFile(configPath); err != nil {
		return err
	}
	if err := paths.RecordCLI(); err != nil {
		return fmt.Errorf("record CLI path: %w", err)
	}
	r.WorkingVersion = s.Policy.Needed
	r.Outcomes[configStep] = Completed
	if explicit {
		for _, step := range s.Policy.Steps {
			outcome := r.Outcomes[step.ID]
			if step.Optional && (outcome == Declined || outcome == NotApplicable) {
				delete(r.Outcomes, step.ID)
			}
		}
	}
	return s.save(r)
}

func (s Store) Record(id string, outcome Outcome) error {
	return s.recordStep(id, outcome, false)
}

func (s Store) recordStep(id string, outcome Outcome, reconsider bool) error {
	r, err := s.read()
	if err != nil {
		return err
	}
	st := s.status(r)
	if st.Kind == Newer || r.WorkingVersion != s.Policy.Needed {
		return errors.New("run setup before recording steps for this version")
	}
	for _, step := range s.Policy.Steps {
		if step.ID != id {
			continue
		}
		if !step.accepts(outcome) {
			return fmt.Errorf("invalid outcome %q for setup step %q", outcome, id)
		}
		previous := r.Outcomes[id]
		// The Linux checklist rechecks widget absence after an explicit No.
		retireBar := reconsider && id == "bar" && outcome == Declined
		reconsiderAllowed := reconsider && step.Optional && (previous == Declined || previous == NotApplicable || (previous == Completed && retireBar))
		if previous != outcome && st.NextStep != id && !reconsiderAllowed {
			return fmt.Errorf("next setup step is %q, not %q", st.NextStep, id)
		}
		r.Outcomes[id] = outcome
		if id == "bar" && (retireBar || (r.BarAttempt == "verified" && outcome == Completed)) {
			r.BarAttempt = ""
		}
		return s.save(r)
	}
	return fmt.Errorf("unknown setup step %q", id)
}

func (s Store) save(r record) error {
	if r.Version < s.Policy.Needed && s.status(r).NextStep == "" {
		r.Version = s.Policy.Needed
		r.ActivationPending = s.Policy.TrackActivation
		r.ActivationRepair = false // An unfinished repair must not limit the new version's activation.
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".setup-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(append(data, '\n'))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), s.Path)
}

func (s Store) Clear() error {
	dir := filepath.Dir(s.Path)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), ".setup-notice-") {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
