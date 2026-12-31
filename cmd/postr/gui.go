package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

// cmdGUI starts postr-gui, the native window, and returns. It's a separate
// binary so the CLI doesn't carry a GPU renderer.
func cmdGUI(args []string) error {
	bin := ""
	if exe, err := os.Executable(); err == nil {
		if p := filepath.Join(filepath.Dir(exe), "postr-gui"); fileExists(p) {
			bin = p
		}
	}
	if bin == "" {
		p, err := exec.LookPath("postr-gui")
		if err != nil {
			return errors.New("postr-gui isn't installed; it comes with the Homebrew formula and the release archives")
		}
		bin = p
	}
	cmd := exec.Command(bin, args...)
	return cmd.Start()
}

