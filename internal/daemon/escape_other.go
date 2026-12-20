//go:build !linux

package daemon

func armDictationEscape(_, _ string) dictationEscapeLease { return nil }
