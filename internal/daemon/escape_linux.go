package daemon

import "github.com/idle-hands-llc/cantrip/internal/hypr"

func armDictationEscape(runtimeDir, hotkey string) dictationEscapeLease {
	if lease := hypr.ArmEscape(runtimeDir, hotkey); lease != nil {
		return lease
	}
	return nil
}
