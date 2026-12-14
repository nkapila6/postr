package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const agentLabel = "dev.postr.agent"

// cmdDaemon manages a launchd LaunchAgent: started at login, restarted if it dies.
// LaunchAgents (unlike LaunchDaemons) run as you, in your session, no root needed.
func cmdDaemon(args []string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("daemon install is macOS only; elsewhere run `postr run` from a systemd user unit or similar")
	}
	if len(args) == 0 {
		return errors.New("usage: postr daemon install|uninstall|status")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist")
	domain := fmt.Sprintf("gui/%d", os.Getuid())

	switch args[0] {
	case "install":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		// Homebrew's Cellar path changes with every upgrade and the old one is
		// cleaned up, so keep the stable bin/ link for a brew install
		if real, err := filepath.EvalSymlinks(exe); err == nil && !strings.Contains(real, "/Cellar/") {
			exe = real
		}
		if strings.Contains(exe, "go-build") {
			return errors.New("this is a temporary `go run` binary; build one first: go build -o ~/.local/bin/postr ./cmd/postr")
		}
		logPath := filepath.Join(home, "Library", "Logs", "postr.log")
		if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(plist, agentPlist(exe, logPath), 0o644); err != nil {
			return err
		}
		// bootout first so reinstalling picks up a new binary path; it's fine if it wasn't loaded
		exec.Command("launchctl", "bootout", domain+"/"+agentLabel).Run()
		if out, err := exec.Command("launchctl", "bootstrap", domain, plist).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl bootstrap: %v: %s", err, out)
		}
		fmt.Printf("installed %s\nbinary: %s\nlogs:   %s\n", plist, exe, logPath)
		return nil

	case "uninstall":
		exec.Command("launchctl", "bootout", domain+"/"+agentLabel).Run()
		if err := os.Remove(plist); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fmt.Println("uninstalled")
		return nil

	case "status":
		out, err := exec.Command("launchctl", "print", domain+"/"+agentLabel).CombinedOutput()
		if err != nil {
			fmt.Println("not loaded")
			return nil
		}
		for _, line := range strings.Split(string(out), "\n") {
			l := strings.TrimSpace(line)
			if strings.HasPrefix(l, "state =") || strings.HasPrefix(l, "pid =") ||
				strings.HasPrefix(l, "last exit code =") || strings.HasPrefix(l, "program =") {
				fmt.Println(l)
			}
		}
		return nil
	}
	return fmt.Errorf("unknown daemon command %q", args[0])
}

func agentPlist(exe, logPath string) []byte {
	esc := func(s string) string {
		var b bytes.Buffer
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	// launchd starts with a bare environment, so pass through the few vars postr reads at runtime.
	// Client secrets aren't needed here: they're saved with the token at auth time.
	var env strings.Builder
	for _, k := range []string{"POSTR_HOME", "POSTR_LINKEDIN_VERSION", "POSTR_NOTIFY"} {
		if v := os.Getenv(k); v != "" {
			fmt.Fprintf(&env, "\t\t<key>%s</key><string>%s</string>\n", k, esc(v))
		}
	}
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array><string>%s</string><string>run</string></array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ProcessType</key><string>Background</string>
	<key>StandardOutPath</key><string>%s</string>
	<key>StandardErrorPath</key><string>%s</string>
	<key>EnvironmentVariables</key>
	<dict>
%s	</dict>
</dict>
</plist>
`, agentLabel, esc(exe), esc(logPath), esc(logPath), env.String())
}

// desktopNotify shows a macOS notification. Title and message go in as argv,
// never spliced into the script, so post text can't inject AppleScript.
// POSTR_NOTIFY=off keeps it to the log.
func desktopNotify(title, msg string) {
	log.Printf("%s: %s", title, msg)
	if os.Getenv("POSTR_NOTIFY") == "off" {
		return
	}
	if runtime.GOOS != "darwin" {
		if p, err := exec.LookPath("notify-send"); err == nil {
			exec.Command(p, "--app-name=postr", "postr: "+title, msg).Run()
		}
		return
	}
	exec.Command("osascript",
		"-e", "on run argv",
		"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
		"-e", "end run",
		"postr: "+title, msg).Run()
}
