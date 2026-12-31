// Package service answers whether the scheduler is loaded: a launchd agent on
// macOS, a systemd user service on Linux. Installing it stays in cmd/postr.
package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	AgentLabel = "dev.postr.agent"
	UnitName   = "postr.service"
)

// Running reports whether the scheduler service is loaded. known is false
// where we can't tell (another OS, no systemctl).
func Running() (loaded, known bool) {
	switch runtime.GOOS {
	case "darwin":
		return LaunchdLoaded(), true
	case "linux":
		if _, err := exec.LookPath("systemctl"); err != nil {
			return false, false
		}
		return SystemdLoaded(), true
	}
	return false, false
}

func LaunchdTarget() string { return fmt.Sprintf("gui/%d/%s", os.Getuid(), AgentLabel) }

func LaunchdLoaded() bool {
	return exec.Command("launchctl", "print", LaunchdTarget()).Run() == nil
}

func SystemdLoaded() bool {
	// is-active exits 0 only for active; activating and deactivating count
	// too, or a restart would race the old process
	out, _ := exec.Command("systemctl", "--user", "is-active", UnitName).CombinedOutput()
	st := strings.TrimSpace(string(out))
	return st == "active" || st == "activating" || st == "deactivating" || st == "reloading"
}

// LogPath is where the scheduler's log goes.
func LogPath() string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Logs", "postr.log")
	}
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, "postr", "postr.log")
}
