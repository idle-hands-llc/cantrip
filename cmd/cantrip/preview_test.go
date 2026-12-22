package main

import (
	"slices"
	"strings"
	"testing"
)

func TestPreviewCLIConditionalStopNeverFallsBack(t *testing.T) {
	id := strings.Repeat("A", 26)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "preview_toggle"},
		{[]string{"start"}, "preview_start"},
		{[]string{"stop"}, "preview_stop"},
		{[]string{"stop", "--if-session", id, "17"}, "preview_stop_if " + id + " 17"},
		{[]string{"stop", "--if-session"}, ""},
		{[]string{"stop", "--if-session", id, "0"}, ""},
		{[]string{"stop", "--if-session", id, ""}, ""},
		{[]string{"stop", "--if-session", "other daemon", "17"}, ""},
		{[]string{"start", "--if-session", id, "17"}, ""},
	} {
		got, ok := previewCommand(slices.Clone(tc.args))
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%v = (%q, %v), want %q", tc.args, got, ok, tc.want)
		}
	}
}
