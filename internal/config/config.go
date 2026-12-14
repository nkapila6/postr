// Package config resolves where postr keeps its state on disk.
package config

import (
	"os"
	"path/filepath"
)

// Dir returns the state directory, creating it if needed.
// POSTR_HOME overrides the default so tests and multiple setups don't collide.
func Dir() (string, error) {
	dir := os.Getenv("POSTR_HOME")
	if dir == "" {
		// ~/.config/postr on every OS: one obvious place, rather than
		// ~/Library/Application Support on macOS
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config", "postr")
	}
	// 0700: tokens live here, nobody else should read them
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// Path joins name onto the state directory.
func Path(name string) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// Env returns the first non-empty env var among keys, or def.
func Env(def string, keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return def
}
