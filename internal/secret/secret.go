// Package secret keeps credentials in the macOS Keychain through /usr/bin/security,
// so tokens are encrypted at rest and stay out of backups and dotfile syncs.
// Elsewhere (or with POSTR_TOKEN_STORE=file) callers fall back to 0600 files.
package secret

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

var ErrUnavailable = errors.New("keychain not available")

// Available reports whether the keychain should be used.
func Available() bool {
	if runtime.GOOS != "darwin" || os.Getenv("POSTR_TOKEN_STORE") == "file" {
		return false
	}
	_, err := exec.LookPath("security")
	return err == nil
}

func service() string {
	return serviceFor(os.Getenv("POSTR_HOME"))
}

// serviceFor gives separate state dirs separate keychain entries. A POSTR_HOME
// that is just the default dir, however it's spelled, shares the default
// entries; otherwise setting it explicitly would look logged out.
func serviceFor(home string) string {
	if home == "" {
		return "postr"
	}
	h := filepath.Clean(home)
	if u, err := os.UserHomeDir(); err == nil {
		if h == "~" || strings.HasPrefix(h, "~/") {
			h = filepath.Join(u, h[1:])
		}
		if h == filepath.Join(u, ".config", "postr") {
			return "postr"
		}
	}
	return "postr:" + home
}

// Put stores data under name, replacing any old value.
func Put(name string, data []byte) error {
	if !Available() {
		return ErrUnavailable
	}
	// base64 keeps quoting trivial, and going through `security -i` on stdin keeps
	// the secret out of argv, where any process could read it with ps
	cmd := exec.Command("security", "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %q -a %q -l %q -w %s\n",
		service(), name, "postr "+name, base64.StdEncoding.EncodeToString(data)))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil || stderr.Len() > 0 {
		return fmt.Errorf("keychain write %s: %v %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Get returns what Put stored.
func Get(name string) ([]byte, error) {
	if !Available() {
		return nil, ErrUnavailable
	}
	out, err := exec.Command("security", "find-generic-password", "-s", service(), "-a", name, "-w").Output()
	if err != nil {
		return nil, fmt.Errorf("keychain read %s: not found (log in again)", name)
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
}
