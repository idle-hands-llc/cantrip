//go:build linux

package paste

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

const (
	editorFocus   = `{"address":"0x123","pid":100,"class":"editor"}`
	terminalFocus = `{"address":"0x123","pid":100,"class":"kitty"}`
)

func newPasteTest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PASTE_TEST_DIR", dir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	for name, script := range map[string]string{
		"hyprctl": `test "$1 $2" = 'activewindow -j' || exit 1
if [ -f published-payload-accessed ] && [ ! -f keys ]; then
    : > dispatch-focus-queried
    if [ -f copy-on-dispatch-focus ]; then mv copy-on-dispatch-focus clip; fi
fi
if [ -f snapshot-served ] && [ ! -f published ] && [ -f copy-on-prewrite-focus ]; then
    mv copy-on-prewrite-focus clip
fi
cat focus`,
		"wl-paste": `# After the changed selection has been reported, another access is a retry.
if [ -f change-reported ]; then : > retried-after-change; fi
if [ "$1" = --list-types ]; then
    : > list-accessed
    if [ -f changed-selection-read ]; then : > change-reported; fi
    if [ -f types ]; then
        cat types
    else
        if [ -f empty-stderr ]; then cat empty-stderr >&2
        else printf 'Nothing is copied\n' >&2
        fi
        if [ -f empty-stdout ]; then cat empty-stdout; fi
        if [ -f pending-clip ]; then
            mv pending-clip clip
            printf 'text/plain;charset=utf-8\n' > types
        fi
        if [ -f empty-exit ]; then exit "$(cat empty-exit)"; fi
        exit 1
    fi
else
    [ "$1 $2" = '--no-newline --type' ] || exit 1
    : > payload-accessed
    if [ -f payload-stdout ] || [ -f payload-stderr ]; then
        if [ -f payload-stdout ]; then cat payload-stdout; fi
        if [ -f payload-stderr ]; then cat payload-stderr >&2; fi
        exit 1
    fi
    if [ -f keys ]; then phase=restore
    elif [ -f dispatch-focus-queried ]; then phase=dispatch
    elif [ -f published ]; then phase=readback
    elif [ -f snapshot-served ]; then phase=prewrite
    else phase=snapshot
    fi
    if [ -f published ]; then : > published-payload-accessed; fi
    # Switch just before the payload, regardless of how often types were listed.
    if [ -f "offer-on-$phase-payload" ]; then
        mv "offer-on-$phase-payload" types
        : > changed-selection-read
    fi
    grep -Fxq -- "$3" types || exit 1
    [ "$3" != 'text/html' ] || exit 1
    [ ! -f read-error ] || exit 1
    if [ "$phase" = readback ] && [ -f readback-error ]; then mv readback-error readback-failed; exit 1; fi
    # A second recovery attempt would succeed and incorrectly restore the clipboard.
    if [ -f readback-failed ] && [ -f recovery-error ]; then rm recovery-error; exit 1; fi
    cat clip || exit 1
    if [ -f replaced-on-publication ]; then : > changed-selection-read; fi
    if [ -f "focus-on-$phase-payload" ]; then mv "focus-on-$phase-payload" focus; fi
    if [ "$phase" = snapshot ]; then
        : > snapshot-served
        if [ -f pending-clip ]; then mv pending-clip clip; fi
        if [ -f one-use ]; then rm -f types clip; fi
        if [ -p snapshot-gate ]; then
            printf 'ready\n' > snapshot-ready
            read -r release < snapshot-gate
        fi
    fi
fi`,
		"wl-copy": `printf '%s\n' "$*" >> writes
[ ! -f copy-error ] || exit 1
if [ "$1" = --clear ]; then
    rm -f types clip
else
    cat > clip
    printf '%s\n' "$2" > types
fi
: > published
if [ -f pending-focus ]; then mv pending-focus focus; fi
if [ -f after-write ]; then
    mv after-write clip
    : > replaced-on-publication
fi
if [ -f after-write-types ]; then mv after-write-types types; fi
if [ -f copy-error-after-write ]; then rm copy-error-after-write; exit 1; fi`,
		"wtype": `printf '<%s>\n' "$@" >> keys
if [ "$1" = -- ] && [ -f slow-literal ]; then exec sleep 1.2; fi
if [ -f clip ]; then cat clip > at-keys; fi
if [ -f after-keys ]; then mv after-keys clip; fi
if [ -f restore-error ]; then mv restore-error copy-error; fi
[ ! -f key-error ]`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\ncd \"$PASTE_TEST_DIR\" || exit 1\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func pasteTestWrite(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pasteTestRead(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

func TestInsertClipboardDelivery(t *testing.T) {
	const original = "old plain text é\n\n"
	const dictation = "first line\nlast line 🎙"
	const plain = "text/plain;charset=utf-8\n"
	const rich = "text/html\n" + plain
	const sensitive = "x-kde-passwordManagerHint\n" + plain
	const flowed = "text/plain;format=flowed\n" + plain
	const shortcut = "<-M>\n<ctrl>\n<-k>\n<v>\n<-m>\n<ctrl>\n"
	const screenshot = "\x89PNG\r\n\x1a\n\xff\x00\n"
	largeImage := screenshot + strings.Repeat("x", maxClipboardText)
	const terminalShortcut = "<-M>\n<ctrl>\n<-M>\n<shift>\n<-k>\n<v>\n<-m>\n<shift>\n<-m>\n<ctrl>\n"
	for _, tc := range []struct {
		name, focus, types, source      string
		setup                           map[string]string
		wantErr, restoreErr, keys, clip string
		restoredTypes                   string
		forbiddenClipboardEvents        []string
		writes                          int
		skipRestore                     bool
		rejectInitial, truncated        bool
	}{
		{name: "rich copy restores only plain bytes", types: rich, keys: shortcut, clip: original, restoredTypes: plain, writes: 2},
		{name: "terminal shortcut", focus: terminalFocus, types: plain, keys: terminalShortcut, clip: original, restoredTypes: plain, writes: 2},
		{name: "plain text without an explicit charset", types: "text/plain\n", keys: shortcut, clip: original, restoredTypes: "text/plain\n", writes: 2},
		{name: "prefer UTF8_STRING over legacy alias", types: "STRING\nUTF8_STRING\n", keys: shortcut, clip: original, restoredTypes: "UTF8_STRING\n", writes: 2},
		{name: "restore empty (Nothing is copied)", keys: shortcut, writes: 2},
		{name: "restore empty (No selection)", setup: map[string]string{"empty-stderr": " No selection\r\n"}, keys: shortcut, writes: 2},
		{name: "empty diagnostic with extra stderr", setup: map[string]string{"empty-stderr": "No selection\nconnection failed\n"}, rejectInitial: true},
		{name: "empty diagnostic with stdout", setup: map[string]string{"empty-stderr": "No selection\n", "empty-stdout": "\n"}, rejectInitial: true},
		{name: "empty diagnostic with a different exit status", setup: map[string]string{"empty-stderr": "No selection\n", "empty-exit": "2"}, rejectInitial: true},
		{name: "truncated list stdout", setup: map[string]string{"empty-stderr": "No selection\n", "empty-stdout": strings.Repeat("x", (16<<10)+1)}, truncated: true},
		{name: "truncated list stderr", setup: map[string]string{"empty-stderr": "No selection\n" + strings.Repeat("x", 4096)}, truncated: true},
		{name: "truncated payload stdout", types: plain, setup: map[string]string{"payload-stdout": strings.Repeat("x", maxClipboardText+1)}, clip: original, restoredTypes: plain, truncated: true},
		{name: "truncated payload stderr", types: plain, setup: map[string]string{"payload-stderr": strings.Repeat("x", 4097)}, clip: original, restoredTypes: plain, truncated: true},
		{name: "screenshot is restored", types: "image/png\n", source: screenshot, keys: shortcut, clip: screenshot, restoredTypes: "image/png\n", writes: 2},
		{name: "image larger than the text limit", types: "image/png\n", source: largeImage, keys: shortcut, clip: largeImage, restoredTypes: "image/png\n", writes: 2},
		{name: "browser image restores as PNG", types: "image/bmp\nimage/png\ntext/html\n", source: screenshot, keys: shortcut, clip: screenshot, restoredTypes: "image/png\n", writes: 2},
		{name: "plain text wins over an image", types: "image/png\n" + plain, keys: shortcut, clip: original, restoredTypes: plain, writes: 2},
		{name: "image the app does not provide", types: "image/png\n", setup: map[string]string{"clip": ""}, wantErr: "could not save", restoredTypes: "image/png\n"},
		{name: "neither text nor image", types: "text/uri-list\n", wantErr: "could not save", clip: original, restoredTypes: "text/uri-list\n", forbiddenClipboardEvents: []string{"payload-accessed"}},
		{name: "sensitive clipboard is not read", types: sensitive, wantErr: "sensitive", clip: original, restoredTypes: sensitive, forbiddenClipboardEvents: []string{"payload-accessed"}},
		{name: "legacy STRING is not relabeled", types: "STRING\n", source: "caf\xe9", wantErr: "could not save", clip: "caf\xe9", restoredTypes: "STRING\n", forbiddenClipboardEvents: []string{"payload-accessed"}},
		{name: "legacy charset is refused", types: "text/plain;charset=iso-8859-1\n", source: "caf\xe9", wantErr: "could not save", clip: "caf\xe9", restoredTypes: "text/plain;charset=iso-8859-1\n", forbiddenClipboardEvents: []string{"payload-accessed"}},
		{name: "invalid UTF-8 plain text", types: "text/plain\n", source: "caf\xe9", wantErr: "UTF-8", clip: "caf\xe9", restoredTypes: "text/plain\n"},
		{name: "unreadable text", types: plain, setup: map[string]string{"read-error": ""}, wantErr: "could not save", clip: original, restoredTypes: plain},
		{name: "changed snapshot", types: plain, setup: map[string]string{"pending-clip": "new copy"}, wantErr: "clipboard changed", clip: "new copy", restoredTypes: plain},
		{name: "offer changes between snapshot list and payload", types: plain, setup: map[string]string{"offer-on-snapshot-payload": rich}, wantErr: "clipboard changed", clip: original, restoredTypes: rich},
		{name: "offer changes during prewrite recheck", types: plain, setup: map[string]string{"offer-on-prewrite-payload": rich}, wantErr: "clipboard changed", clip: original, restoredTypes: rich},
		{name: "focus lost before one-use snapshot", types: plain, setup: map[string]string{"focus": `{}`, "one-use": ""}, wantErr: "focused window", clip: original, restoredTypes: plain, forbiddenClipboardEvents: []string{"list-accessed", "payload-accessed"}},
		{name: "copy during prewrite focus check", types: plain, setup: map[string]string{"copy-on-prewrite-focus": "new copy"}, wantErr: "clipboard changed", clip: "new copy", restoredTypes: plain},
		{name: "focus lost during prewrite clipboard read", types: plain, setup: map[string]string{"focus-on-prewrite-payload": `{}`}, wantErr: "focused window", clip: original, restoredTypes: plain},
		{name: "empty replaced before write", setup: map[string]string{"pending-clip": "new copy"}, wantErr: "clipboard changed", clip: "new copy", restoredTypes: plain},
		{name: "changed after write before keys", types: plain, setup: map[string]string{"after-write": "new copy"}, wantErr: "clipboard changed", clip: "new copy", restoredTypes: plain, writes: 1},
		{name: "offer changes during readback", types: plain, setup: map[string]string{"offer-on-readback-payload": rich}, wantErr: "clipboard changed", clip: dictation, restoredTypes: rich, writes: 1},
		{name: "same text with a foreign alias", types: plain, setup: map[string]string{"after-write-types": flowed}, wantErr: "clipboard changed", clip: dictation, restoredTypes: flowed, writes: 1, forbiddenClipboardEvents: []string{"published-payload-accessed"}},
		{name: "explicit dictation MIME required", types: plain, setup: map[string]string{"after-write-types": "text/plain\nUTF8_STRING\n"}, wantErr: "clipboard changed", clip: dictation, restoredTypes: "text/plain\nUTF8_STRING\n", writes: 1, forbiddenClipboardEvents: []string{"published-payload-accessed"}},
		{name: "known wl-copy aliases", types: plain, setup: map[string]string{"after-write-types": "text/plain\nTEXT\nSTRING\nUTF8_STRING\n" + plain}, keys: shortcut, clip: original, restoredTypes: plain, writes: 2},
		{name: "copy during dispatch focus check", types: plain, setup: map[string]string{"copy-on-dispatch-focus": "new copy"}, wantErr: "clipboard changed", clip: "new copy", restoredTypes: plain, writes: 1},
		{name: "focus lost during dispatch clipboard recheck", types: plain, setup: map[string]string{"focus-on-dispatch-payload": `{}`}, wantErr: "focused window", clip: original, restoredTypes: plain, writes: 2},
		{name: "changed after keys", types: plain, setup: map[string]string{"after-keys": "new copy"}, keys: shortcut, clip: "new copy", restoredTypes: plain, writes: 1, skipRestore: true},
		{name: "offer changes during restoration read", types: plain, setup: map[string]string{"offer-on-restore-payload": rich}, keys: shortcut, clip: dictation, restoredTypes: rich, writes: 1, skipRestore: true},
		{name: "late focus loss restores original", types: plain, setup: map[string]string{"pending-focus": `{"address":"0x456","pid":100,"class":"editor"}`}, wantErr: "focused window changed", clip: original, restoredTypes: plain, writes: 2},
		{name: "late focus loss restores empty", setup: map[string]string{"pending-focus": `{}`}, wantErr: "focused window", writes: 2},
		{name: "copy failure before publication", types: plain, setup: map[string]string{"copy-error": ""}, wantErr: "wl-copy", clip: original, restoredTypes: plain, writes: 1},
		{name: "copy failure before publication with identical text", types: plain, source: dictation, setup: map[string]string{"copy-error": ""}, wantErr: "wl-copy", clip: dictation, restoredTypes: plain, writes: 1},
		{name: "copy failure after publication", types: plain, setup: map[string]string{"copy-error-after-write": ""}, wantErr: "wl-copy", clip: original, restoredTypes: plain, writes: 2},
		{name: "copy reports failure and first readback fails", types: plain, setup: map[string]string{"copy-error-after-write": "", "readback-error": ""}, wantErr: "wl-copy", clip: original, restoredTypes: plain, writes: 2},
		{name: "copy failure followed by an external copy", types: plain, setup: map[string]string{"copy-error-after-write": "", "after-write": "new copy"}, wantErr: "wl-copy", clip: "new copy", restoredTypes: plain, writes: 1},
		{name: "recover from transient readback failure without dispatch", types: plain, setup: map[string]string{"readback-error": ""}, wantErr: "could not verify clipboard", clip: original, restoredTypes: plain, writes: 2},
		{name: "unverifiable after recovery read", types: plain, setup: map[string]string{"readback-error": "", "recovery-error": ""}, wantErr: "could not verify clipboard", restoreErr: "restoration", clip: dictation, restoredTypes: plain, writes: 1},
		{name: "key helper failure", types: plain, setup: map[string]string{"key-error": ""}, wantErr: "wtype", keys: shortcut, clip: original, restoredTypes: plain, writes: 2},
		{name: "restore failure", types: plain, setup: map[string]string{"restore-error": ""}, restoreErr: "restore clipboard", keys: shortcut, clip: dictation, restoredTypes: plain, writes: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newPasteTest(t)
			focus := tc.focus
			if focus == "" {
				focus = editorFocus
			}
			pasteTestWrite(t, dir, "focus", focus)
			if tc.types != "" {
				pasteTestWrite(t, dir, "types", tc.types)
				source := tc.source
				if source == "" {
					source = original
				}
				pasteTestWrite(t, dir, "clip", source)
			}
			dest, err := platform.CurrentDestination(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range tc.setup {
				pasteTestWrite(t, dir, name, value)
			}
			restored, err := Insert(dictation, "clipboard", dest)
			if restored != nil {
				select {
				case restoreErr, ok := <-restored:
					if (!ok) != tc.skipRestore {
						t.Errorf("restoration skipped = %t, want %t", !ok, tc.skipRestore)
					}
					assertPasteError(t, restoreErr, tc.restoreErr)
				case <-time.After(10 * time.Second):
					t.Fatal("restoration did not finish")
				}
			} else if tc.restoreErr != "" || tc.skipRestore {
				t.Fatal("missing restoration result")
			}
			if tc.rejectInitial || tc.truncated {
				if err == nil || restored != nil {
					t.Errorf("initial clipboard read was not refused: err=%v, restoration scheduled=%t", err, restored != nil)
				}
				// Truncation must win over the helper exit regardless of pipe chunking.
				var exit *exec.ExitError
				if tc.truncated && (!errors.Is(err, errClipboardOutputTooLarge) || errors.As(err, &exit)) {
					t.Errorf("expected a size-limit error without a helper exit: %v", err)
				}
			} else {
				assertPasteError(t, err, tc.wantErr)
			}
			for _, event := range append([]string{"retried-after-change"}, tc.forbiddenClipboardEvents...) {
				if _, err := os.Stat(filepath.Join(dir, event)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected clipboard event %q (stat error: %v)", event, err)
				}
			}
			if got := pasteTestRead(t, dir, "keys"); got != tc.keys {
				t.Errorf("keys = %q, want %q", got, tc.keys)
			}
			if tc.keys != "" && pasteTestRead(t, dir, "at-keys") != dictation {
				t.Error("clipboard at dispatch did not contain the literal dictation")
			}
			if got := pasteTestRead(t, dir, "clip"); got != tc.clip {
				t.Errorf("clipboard = %q, want %q", got, tc.clip)
			}
			if got := pasteTestRead(t, dir, "types"); got != tc.restoredTypes {
				t.Errorf("clipboard types = %q, want %q", got, tc.restoredTypes)
			}
			if got := pasteTestRead(t, dir, "writes"); strings.Count(got, "\n") != tc.writes || (tc.writes > 0 && !strings.HasPrefix(got, "--type "+plain)) {
				t.Errorf("clipboard writes = %q; want %d writes with UTF-8 first", got, tc.writes)
			}
		})
	}
}

func TestQuickSecondDictationRestoresTheOriginalClipboard(t *testing.T) {
	const original = "copied before dictating"
	dir := newPasteTest(t)
	pasteTestWrite(t, dir, "focus", editorFocus)
	pasteTestWrite(t, dir, "types", "text/plain;charset=utf-8\n")
	pasteTestWrite(t, dir, "clip", original)
	dest, err := platform.CurrentDestination(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var results []<-chan error
	for _, text := range []string{"first dictation", "second dictation"} {
		restored, err := Insert(text, "clipboard", dest)
		if err != nil || restored == nil {
			t.Fatalf("%s was not pasted: %v", text, err)
		}
		if got := pasteTestRead(t, dir, "at-keys"); got != text {
			t.Fatalf("pasted %q, want %q", got, text)
		}
		results = append(results, restored)
	}
	for _, restored := range results {
		select {
		case err := <-restored:
			assertPasteError(t, err, "")
		case <-time.After(10 * time.Second):
			t.Fatal("restoration did not finish")
		}
	}
	if got := pasteTestRead(t, dir, "clip"); got != original {
		t.Fatalf("clipboard = %q, want %q", got, original)
	}
}

func TestInsertDirectTyping(t *testing.T) {
	for _, tc := range []struct{ text, focus, wantErr, keys string }{
		{"--literal text é", editorFocus, "", "<-->\n<--literal text é>\n"},
		{"first\nsecond", editorFocus, "control characters", ""},
		{"first\rsecond", editorFocus, "control characters", ""},
		{"first\tsecond", editorFocus, "control characters", ""},
		{"first\x00second", editorFocus, "control characters", ""},
		{"first\u2028second", editorFocus, "line breaks", ""},
		{"literal", `{"address":"0x123","pid":200,"class":"editor"}`, "focused window changed", ""},
		{"literal", `{}`, "focused window", ""},
		{"literal", "", "focused window", ""},
	} {
		t.Run(tc.text+"/"+tc.focus, func(t *testing.T) {
			dir := newPasteTest(t)
			pasteTestWrite(t, dir, "focus", editorFocus)
			dest, err := platform.CurrentDestination(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			pasteTestWrite(t, dir, "focus", tc.focus)
			restored, err := Insert(tc.text, "wtype", dest)
			if restored != nil {
				t.Fatal("direct typing scheduled clipboard restoration")
			}
			assertPasteError(t, err, tc.wantErr)
			if got := pasteTestRead(t, dir, "keys"); got != tc.keys {
				t.Errorf("keys = %q, want %q", got, tc.keys)
			}
			if got := pasteTestRead(t, dir, "writes"); got != "" {
				t.Errorf("direct typing changed clipboard: %q", got)
			}
		})
	}
}

func TestInsertDirectTypingAllowsLongLiteral(t *testing.T) {
	dir := newPasteTest(t)
	pasteTestWrite(t, dir, "focus", editorFocus)
	pasteTestWrite(t, dir, "slow-literal", "")
	dest, err := platform.CurrentDestination(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("x", 300)
	restored, err := Insert(text, "wtype", dest)
	if err != nil || restored != nil {
		t.Fatalf("long literal did not finish without clipboard restoration: %v", err)
	}
	if pasteTestRead(t, dir, "keys") != "<-->\n<"+text+">\n" || pasteTestRead(t, dir, "writes") != "" {
		t.Fatal("long literal did not use a single direct helper call without clipboard writes")
	}
}

func TestInsertDirectTypingFailureWarnsAboutPartialText(t *testing.T) {
	dir := newPasteTest(t)
	pasteTestWrite(t, dir, "focus", editorFocus)
	pasteTestWrite(t, dir, "key-error", "")
	dest, err := platform.CurrentDestination(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Insert("some literal text", "wtype", dest)
	assertPasteError(t, err, "partial typing")
	if restored != nil || pasteTestRead(t, dir, "keys") != "<-->\n<some literal text>\n" || pasteTestRead(t, dir, "writes") != "" {
		t.Fatal("failed direct typing was retried or changed the clipboard")
	}
}

func TestInsertDoesNotOverwriteRacingManualCopy(t *testing.T) {
	dir := newPasteTest(t)
	pasteTestWrite(t, dir, "focus", editorFocus)
	pasteTestWrite(t, dir, "types", "text/plain;charset=utf-8\n")
	pasteTestWrite(t, dir, "clip", "same text")
	dest, err := platform.CurrentDestination(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	openFIFO := func(name string) *os.File {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	ready, release := openFIFO("snapshot-ready"), openFIFO("snapshot-gate")
	if err := ready.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		restored, err := Insert("dictation", "clipboard", dest)
		if restored != nil {
			<-restored
		}
		done <- err
	}()
	var b [1]byte
	if _, err := ready.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	copyErr := Copy(ctx, "same text") // Byte comparison alone cannot see this intentional copy.
	if _, err := release.WriteString("release\n"); err != nil {
		t.Fatal(err)
	}
	if copyErr != nil {
		t.Fatal(copyErr)
	}
	assertPasteError(t, <-done, "clipboard changed")
	if writes := pasteTestRead(t, dir, "writes"); strings.Count(writes, "\n") != 1 || pasteTestRead(t, dir, "keys") != "" {
		t.Fatalf("expected only the manual copy, got writes %q", writes)
	}
}

func TestRestoreClipboardKeepsManualCopyAfterDispatch(t *testing.T) {
	// Drive the dispatch/restore boundary directly, without depending on the app's read delay.
	dir := newPasteTest(t)
	const text = "dictation"
	pasteTestWrite(t, dir, "focus", editorFocus)
	pasteTestWrite(t, dir, "types", utf8TextMIME+"\n")
	pasteTestWrite(t, dir, "clip", "previous text")
	dest, err := platform.CurrentDestination(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := readClipboard(nil)
	if err != nil {
		t.Fatal(err)
	}
	seq, err := replaceClipboard(pasteSeq.Load(), saved, text, dest)
	if err != nil {
		t.Fatal(err)
	}
	written, dispatched, err := dispatchClipboardPaste(seq, text, dest, true)
	if err != nil || !dispatched {
		t.Fatalf("clipboard dispatch = %t, %v", dispatched, err)
	}
	if err := Copy(t.Context(), text); err != nil {
		t.Fatal(err)
	}
	assertPasteError(t, restoreClipboard(seq, saved, text, written), "clipboard changed")
	if got := pasteTestRead(t, dir, "writes"); strings.Count(got, "\n") != 2 {
		t.Errorf("restore attempted after manual copy: %q", got)
	}
	if got := pasteTestRead(t, dir, "clip"); got != text {
		t.Errorf("manual copy was replaced by %q", got)
	}
}

func assertPasteError(t *testing.T, err error, phrase string) {
	t.Helper()
	if (phrase == "" && err != nil) || (phrase != "" && (err == nil || !strings.Contains(err.Error(), phrase))) {
		t.Fatalf("error = %v, want %q", err, phrase)
	}
}
