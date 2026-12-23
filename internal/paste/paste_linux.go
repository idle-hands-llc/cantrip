//go:build linux

package paste

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

const (
	utf8TextMIME         = "text/plain;charset=utf-8"
	clipboardOpTimeout   = 2 * time.Second // Bounds a stalled app or helper; a busy computer can need over 300 ms.
	clipboardPipeTimeout = time.Second
	maxClipboardText     = 1 << 20
	maxClipboardImage    = 64 << 20
	wtypeShortcutTimeout = time.Second
)

var (
	pasteSeq            atomic.Uint64
	clipMu              sync.Mutex
	insertMu            sync.Mutex // Held until restoration, so the next Insert saves the original clipboard.
	errClipboardChanged = errors.New("clipboard changed")
)

func Copy(ctx context.Context, text string) error {
	if _, bounded := ctx.Deadline(); bounded {
		if !clipMu.TryLock() {
			return errors.New("clipboard is busy")
		}
	} else {
		clipMu.Lock()
	}
	defer clipMu.Unlock()
	if err := writeClipboard(ctx, utf8TextMIME, []byte(text)); err != nil {
		return err
	}
	// Even a byte-identical manual copy should prevent a pending dictation write or restore.
	pasteSeq.Add(1)
	return nil
}

// Insert checks the Stop-time window before changing the clipboard and dispatching keys.
// Users should leave the intended field active until delivery: a window is not a field or
// chat thread, and apps may act on pasted text. A dispatched shortcut is not proof of insertion.
// Wayland has no atomic compare-and-swap here: identical external copies can be indistinguishable,
// and focus or selection can still change after the last check. Only plain text is restored,
// or an image when there is no plain text.
// The optional restoration channel delivers a result separate from dispatch, or closes
// without one when the clipboard no longer matches the write.
func Insert(text, mode string, dest platform.Destination) (<-chan error, error) {
	if text == "" {
		return nil, nil
	}
	if mode == "wtype" {
		if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
			return nil, errors.New("direct typing refused text with control characters or line breaks")
		}
		if err := checkFocused(dest); err != nil {
			return nil, err
		}
		// Budget for wtype's 4 ms per key plus round trips, with a bounded wait.
		timeout := min(30*time.Second, wtypeShortcutTimeout+8*time.Millisecond*time.Duration(utf8.RuneCountInString(text)))
		if err := runWtype(timeout, "--", text); err != nil {
			return nil, fmt.Errorf("check for partial typing before using the full copy: %w", err)
		}
		return nil, nil
	}
	if len(text) > maxClipboardText {
		return nil, errors.New("dictation is too large to verify the clipboard write")
	}

	insertMu.Lock()
	restoring := false
	defer func() {
		if !restoring {
			insertMu.Unlock()
		}
	}()
	seq := pasteSeq.Load()
	if err := checkFocused(dest); err != nil {
		return nil, err
	}
	saved, err := readClipboard(nil)
	if err != nil {
		return nil, fmt.Errorf("could not save the clipboard: %w", err)
	}
	if !isImage(saved.mime) && !utf8.Valid(saved.data) {
		return nil, errors.New("could not save the clipboard: plain text is not valid UTF-8")
	}
	seq, err = replaceClipboard(seq, saved, text, dest)
	if seq == 0 {
		return nil, err // No write attempted.
	}

	time.Sleep(15 * time.Millisecond) // Give the selection time to become available before reading it back.
	writtenTypes, attemptedKeys, dispatchErr := dispatchClipboardPaste(seq, text, dest, err == nil)
	if err == nil {
		err = dispatchErr
	}
	if errors.Is(dispatchErr, errClipboardChanged) {
		return nil, err // Never retry an observed mismatch.
	}
	// A failed write can have published, and a failed readback can be transient.
	// In either case, the worker gets one guarded read to verify and restore, but no keys were sent.
	restored := make(chan error, 1)
	restoring = true
	go func() {
		defer insertMu.Unlock()
		if attemptedKeys {
			time.Sleep(time.Second) // A slow app that reads after the restore would paste the old clipboard.
		}
		defer close(restored)
		if err := restoreClipboard(seq, saved, text, writtenTypes); !errors.Is(err, errClipboardChanged) {
			restored <- err
		}
	}()
	return restored, err
}

func checkFocused(dest platform.Destination) error {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardOpTimeout)
	defer cancel()
	return dest.CheckFocused(ctx)
}

func runWtype(timeout time.Duration, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := exec.CommandContext(ctx, "wtype", args...).Run(); err != nil {
		return fmt.Errorf("wtype failed: %w", err)
	}
	return nil
}

func replaceClipboard(seq uint64, saved clipboardSelection, text string, dest platform.Destination) (uint64, error) {
	clipMu.Lock()
	defer clipMu.Unlock()
	if pasteSeq.Load() != seq {
		return 0, fmt.Errorf("%w before replacement", errClipboardChanged)
	}
	if err := checkFocused(dest); err != nil {
		return 0, err
	}
	current, err := readClipboard(func(types []string) bool { return slices.Equal(saved.types, types) })
	if err != nil {
		return 0, fmt.Errorf("could not recheck clipboard before replacement: %w", err)
	}
	if !bytes.Equal(current.data, saved.data) {
		return 0, fmt.Errorf("%w before replacement", errClipboardChanged)
	}
	if err := checkFocused(dest); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), clipboardOpTimeout)
	defer cancel()
	err = writeClipboard(ctx, utf8TextMIME, []byte(text))
	return pasteSeq.Add(1), err // An unsuccessful helper may still have published.
}

func dispatchClipboardPaste(seq uint64, text string, dest platform.Destination, allowKeys bool) ([]string, bool, error) {
	clipMu.Lock()
	defer clipMu.Unlock()
	if pasteSeq.Load() != seq {
		return nil, false, fmt.Errorf("%w before paste", errClipboardChanged)
	}
	types, err := verifyClipboardWrite(text, nil)
	if err != nil {
		return types, false, fmt.Errorf("could not verify clipboard before paste: %w", err)
	}
	if !allowKeys {
		return types, false, nil
	}
	if err := checkFocused(dest); err != nil {
		return types, false, err
	}
	// Recheck the write after querying focus, then guard against focus loss during that read.
	if _, err := verifyClipboardWrite(text, types); err != nil {
		return types, false, fmt.Errorf("could not recheck clipboard before paste: %w", err)
	}
	if err := checkFocused(dest); err != nil {
		return types, false, err
	}
	if dest.IsTerminal() {
		return types, true, runWtype(wtypeShortcutTimeout, "-M", "ctrl", "-M", "shift", "-k", "v", "-m", "shift", "-m", "ctrl")
	}
	return types, true, runWtype(wtypeShortcutTimeout, "-M", "ctrl", "-k", "v", "-m", "ctrl")
}

// With no prior readback, require the dictation MIME and allow only wl-copy text aliases.
func verifyClipboardWrite(text string, types []string) ([]string, error) {
	current, err := readClipboard(func(offered []string) bool {
		if types != nil {
			return slices.Equal(types, offered)
		}
		return slices.Contains(offered, utf8TextMIME) && !slices.ContainsFunc(offered, func(mime string) bool {
			switch mime {
			case utf8TextMIME, "text/plain", "TEXT", "STRING", "UTF8_STRING":
				return false
			default:
				return true
			}
		})
	})
	// A successful payload read can establish a mismatch even if relisting failed.
	if current.mime != "" && !bytes.Equal(current.data, []byte(text)) {
		return nil, errClipboardChanged
	}
	return current.types, err
}

func restoreClipboard(seq uint64, saved clipboardSelection, text string, types []string) error {
	clipMu.Lock()
	defer clipMu.Unlock()
	if pasteSeq.Load() != seq {
		return errClipboardChanged
	}
	currentTypes, err := verifyClipboardWrite(text, types)
	if err != nil {
		return fmt.Errorf("could not verify clipboard for restoration: %w", err)
	}
	if slices.Equal(currentTypes, saved.types) && bytes.Equal(saved.data, []byte(text)) {
		return nil // The saved selection already matches, including after a failed write.
	}
	ctx, cancel := context.WithTimeout(context.Background(), clipboardOpTimeout)
	defer cancel()
	if err := writeClipboard(ctx, saved.mime, saved.data); err != nil {
		return fmt.Errorf("could not restore clipboard: %w", err)
	}
	return nil
}

func writeClipboard(ctx context.Context, mime string, data []byte) error {
	args := []string{"--clear"}
	if mime != "" {
		args = []string{"--type", mime}
	}
	cmd := exec.CommandContext(ctx, "wl-copy", args...)
	cmd.WaitDelay = clipboardPipeTimeout // Bound a stalled stdin pipe after cancellation.
	cmd.Stdin = bytes.NewReader(data)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("wl-copy failed: %w", err)
	}
	return nil
}

type clipboardSelection struct {
	types []string
	mime  string
	data  []byte
}

func readClipboard(acceptTypes func([]string) bool) (clipboardSelection, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardOpTimeout)
	defer cancel()
	types, err := listClipboardTypes(ctx)
	if err != nil {
		return clipboardSelection{}, err
	}
	if acceptTypes != nil && !acceptTypes(types) {
		return clipboardSelection{}, errClipboardChanged
	}
	if len(types) == 0 {
		return clipboardSelection{}, nil
	}
	selected, priority := "", 0
	for _, offered := range types {
		if strings.EqualFold(offered, "x-kde-passwordManagerHint") {
			return clipboardSelection{}, errors.New("clipboard is marked sensitive")
		}
		if p := formatPriority(offered); p > priority {
			selected, priority = offered, p
		}
	}
	if selected == "" {
		return clipboardSelection{}, errors.New("it has no UTF-8 plain text or image")
	}
	limit := maxClipboardText
	if isImage(selected) {
		limit = maxClipboardImage
	}
	data, _, readErr := clipboardOutput(ctx, limit, "--no-newline", "--type", selected)
	// A MIME request can land on a different owner than the list request did.
	// Check even on a payload error so a detected change is never retried.
	after, err := listClipboardTypes(ctx)
	if err == nil && !slices.Equal(types, after) {
		return clipboardSelection{}, errClipboardChanged
	}
	if readErr != nil {
		return clipboardSelection{types: types}, fmt.Errorf("wl-paste could not read %s: %w", selected, readErr)
	}
	if isImage(selected) && len(data) == 0 {
		return clipboardSelection{types: types}, errors.New("the app that copied the image did not provide it")
	}
	return clipboardSelection{types, selected, data}, err
}

func listClipboardTypes(ctx context.Context) ([]string, error) {
	out, stderr, err := clipboardOutput(ctx, 16<<10, "--list-types")
	if err != nil {
		// Only an exact wl-paste empty-selection diagnostic is safe to treat as empty.
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && len(out) == 0 {
			switch strings.TrimSpace(string(stderr)) {
			case "Nothing is copied", "No selection":
				return nil, nil
			}
		}
		return nil, fmt.Errorf("wl-paste could not list clipboard types: %w", err)
	}
	types := strings.Split(strings.TrimSpace(string(out)), "\n")
	slices.Sort(types)
	return types, nil
}

func isImage(mime string) bool { return strings.HasPrefix(mime, "image/") }

// formatPriority ranks the formats that can be restored; zero means none.
func formatPriority(offered string) int {
	switch offered {
	case utf8TextMIME:
		return 5
	case "UTF8_STRING":
		return 4
	case "image/png":
		return 2
	}
	if isImage(offered) {
		return 1
	}
	kind, params, err := mime.ParseMediaType(offered)
	if err != nil || kind != "text/plain" {
		return 0
	}
	if charset, specified := params["charset"]; specified {
		if strings.EqualFold(charset, "utf-8") {
			return 4
		}
		return 0
	}
	return 3
}

var errClipboardOutputTooLarge = errors.New("clipboard read exceeded size limit")

type boundedClipboardOutput struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *boundedClipboardOutput) Write(p []byte) (int, error) {
	if len(p) > b.max-b.buf.Len() {
		b.truncated = true
		return 0, errClipboardOutputTooLarge
	}
	return b.buf.Write(p)
}

func clipboardOutput(ctx context.Context, limit int, args ...string) (out, stderr []byte, err error) {
	stdout := boundedClipboardOutput{max: limit}
	failure := boundedClipboardOutput{max: 4096}
	cmd := exec.CommandContext(ctx, "wl-paste", args...)
	cmd.WaitDelay = clipboardPipeTimeout
	cmd.Stdout, cmd.Stderr = &stdout, &failure
	err = cmd.Run()
	// Run can report the process exit instead of the pipe write error.
	if stdout.truncated || failure.truncated {
		return nil, nil, errClipboardOutputTooLarge
	}
	return stdout.buf.Bytes(), failure.buf.Bytes(), err
}
