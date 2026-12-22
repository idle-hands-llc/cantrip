package config

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

const (
	themeHistoryLimit    = 24
	shortThemeLimit      = 7
	maxThemeHistoryBytes = 4 << 10
)

func themeHistoryPath() string { return filepath.Join(StateDir(), "theme-history.json") }

// ThemeHistory is a best-effort list of saved themes, newest addition first. The catalog filters unavailable IDs.
func ThemeHistory() []string {
	path := themeHistoryPath()
	if !filepath.IsAbs(path) {
		return nil
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxThemeHistoryBytes {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, maxThemeHistoryBytes+1))
	var ids []string
	if err != nil || len(data) > maxThemeHistoryBytes || json.Unmarshal(data, &ids) != nil {
		return nil
	}
	var ordered []string
	for _, id := range ids {
		if validGlowStyle(id) && !slices.Contains(ordered, id) {
			ordered = append(ordered, id)
			if len(ordered) == themeHistoryLimit {
				break
			}
		}
	}
	return ordered
}

// ShortThemes lists the quick choices: saved history, then built-ins. The order does not depend
// on the current theme, so choosing a listed theme does not move the others.
func ShortThemes(current string, history []string, available func(string) bool) []string {
	var ids []string
	for _, id := range slices.Concat(history, GlowStyles) {
		if available(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	ids = ids[:min(len(ids), shortThemeLimit)]
	if available(current) && !slices.Contains(ids, current) {
		ids = append([]string{current}, ids[:min(len(ids), shortThemeLimit-1)]...)
	}
	return ids
}

// rememberTheme adds a saved theme that the short list does not already show. It runs after persistence, while the config writer still owns its lock.
func rememberTheme(configPath, id string) {
	path := themeHistoryPath()
	if !filepath.IsAbs(path) {
		return
	}
	// A custom config path can resolve to the state file. Do not relock or overwrite it.
	if history, err := os.Stat(path); err == nil {
		if config, err := os.Stat(configPath); err == nil && os.SameFile(config, history) {
			return
		}
	}
	unlock, err := lockConfigFile(path)
	if err != nil {
		return
	}
	defer unlock()
	history := ThemeHistory()
	if slices.Contains(ShortThemes("", history, validGlowStyle), id) {
		return
	}
	ids := slices.DeleteFunc(history, func(old string) bool { return old == id })
	ids = append([]string{id}, ids...)
	data, _ := json.Marshal(ids[:min(len(ids), themeHistoryLimit)])
	_ = writeFileSecure(path, data)
}
