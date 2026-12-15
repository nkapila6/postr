package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const unitName = "postr.service"

func systemdService(home string) (service, error) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return service{}, errors.New("no systemctl here; run `postr run` under your own service manager")
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	ctl := func(args ...string) ([]byte, error) {
		return exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	}
	s := service{
		file:    filepath.Join(cfg, "systemd", "user", unitName),
		logPath: logPath(),
		unload:  func() { ctl("stop", unitName) },
		removed: func() { ctl("disable", unitName); ctl("daemon-reload") },
	}
	s.body = func(exe string) []byte { return systemdUnit(exe, s.logPath) }
	s.loaded = func() bool {
		// is-active exits 0 only for active; activating and deactivating
		// count too, or a restart would race the old process
		out, _ := ctl("is-active", unitName)
		st := strings.TrimSpace(string(out))
		return st == "active" || st == "activating" || st == "deactivating" || st == "reloading"
	}
	s.load = func() error {
		if out, err := ctl("daemon-reload"); err != nil {
			return fmt.Errorf("systemctl --user daemon-reload: %v: %s", err, out)
		}
		if out, err := ctl("enable", "--now", unitName); err != nil {
			return fmt.Errorf("systemctl --user enable --now: %v: %s", err, out)
		}
		return nil
	}
	s.status = func() bool {
		if _, err := os.Stat(s.file); err != nil {
			return false
		}
		out, err := ctl("show", unitName, "-p", "ActiveState,SubState,MainPID,ExecMainStatus")
		if err != nil {
			return false
		}
		names := map[string]string{"ActiveState": "state", "SubState": "substate", "MainPID": "pid", "ExecMainStatus": "last exit code"}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok && names[k] != "" {
				fmt.Printf("%s = %s\n", names[k], v)
			}
		}
		fmt.Printf("unit = %s\n", s.file)
		return true
	}
	s.tip = func() {
		// without lingering, systemd stops user services at logout
		out, err := exec.Command("loginctl", "show-user", os.Getenv("USER"), "-p", "Linger", "--value").Output()
		if err == nil && strings.TrimSpace(string(out)) == "no" {
			fmt.Println("tip: it stops when you log out. To keep it running: loginctl enable-linger $USER")
		}
	}
	return s, nil
}

// systemdUnit is the user service. Restarts are immediate and unlimited like
// launchd's KeepAlive; postr's own crash loop guard decides when to hold posts.
func systemdUnit(exe, logPath string) []byte {
	var env strings.Builder
	fmt.Fprintf(&env, "Environment=%s\n", systemdQuote("PATH="+agentPath()))
	for _, k := range []string{"POSTR_HOME", "POSTR_LINKEDIN_VERSION", "POSTR_NOTIFY", "POSTR_WEBHOOK"} {
		if v := os.Getenv(k); v != "" {
			fmt.Fprintf(&env, "Environment=%s\n", systemdQuote(k+"="+v))
		}
	}
	return fmt.Appendf(nil, `[Unit]
Description=postr scheduler
StartLimitIntervalSec=0

[Service]
ExecStart=%s run
Restart=always
RestartSec=2
%sStandardOutput=append:%s
StandardError=append:%s

[Install]
WantedBy=default.target
`, systemdExec(exe), env.String(), systemdEscapePath(logPath), systemdEscapePath(logPath))
}

// systemdQuote double-quotes a word for a unit file; % starts a specifier.
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%")
	return `"` + r.Replace(s) + `"`
}

// systemdExec is systemdQuote for ExecStart, where $ also expands a variable.
func systemdExec(s string) string {
	return systemdQuote(strings.ReplaceAll(s, "$", "$$"))
}

// systemdEscapePath is for append: targets, which aren't quoted words.
func systemdEscapePath(p string) string {
	return strings.ReplaceAll(p, "%", "%%")
}
