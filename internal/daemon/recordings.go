package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxRecordings           = 5
	pendingRecordingSuffix  = ".wav"
	resolvedRecordingSuffix = ".saved"
	recordingTimeLayout     = "20060102T150405"
)

var recordingStemPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}(\.[0-9]{1,9})?-[0-9]+$`)

func listRecordings(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// ReadDir sorts by name. Appending .saved does not change a recording's age.
	return slices.DeleteFunc(entries, func(entry os.DirEntry) bool {
		stem, ok := strings.CutSuffix(strings.TrimSuffix(entry.Name(), resolvedRecordingSuffix), pendingRecordingSuffix)
		if !entry.Type().IsRegular() || !ok || !recordingStemPattern.MatchString(stem) {
			return true
		}
		stamp, _, _ := strings.Cut(stem, "-")
		_, err := time.Parse(recordingTimeLayout, stamp)
		return err != nil
	}), nil
}

func saveRecording(dir string, seq uint64, wav []byte, resolved bool) (saved bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return false, err
	}
	entries, err := listRecordings(dir)
	if err != nil {
		return false, err
	}

	// A clock step must not make this clip older than any existing Cantrip stamp.
	stamp := time.Now().UTC()
	if len(entries) > 0 {
		prefix, _, _ := strings.Cut(entries[len(entries)-1].Name(), "-")
		previous, _ := time.Parse(recordingTimeLayout, prefix) // Validated by listRecordings.
		if !stamp.After(previous) {
			stamp = previous.Add(time.Nanosecond)
		}
	}
	if stamp.Year() > 9999 {
		return false, errors.New("recording timestamp exceeds filename range")
	}
	name := fmt.Sprintf("%s-%020d%s", stamp.Format(recordingTimeLayout+".000000000"), seq, pendingRecordingSuffix)
	if resolved {
		name += resolvedRecordingSuffix
	}
	path := filepath.Join(dir, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, err
	}
	_, writeErr := file.Write(wav)
	if err := errors.Join(writeErr, file.Chmod(0o600), file.Close()); err != nil {
		return false, errors.Join(err, os.Remove(path))
	}

	// Only prune earlier entries; a pruning failure does not undo this save.
	var pruneErr error
	for _, entry := range entries[:max(0, len(entries)+1-maxRecordings)] {
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			pruneErr = errors.Join(pruneErr, err)
		}
	}
	return true, pruneErr
}

func resolveRecording(path string) error {
	destination := path + resolvedRecordingSuffix
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("resolved recording already exists: %s", destination)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(path, destination)
}
