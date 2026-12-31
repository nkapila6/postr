package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

const agentLabel = "dev.postr.agent"

// service is the OS's way of keeping the scheduler running: a launchd
// LaunchAgent on macOS, a systemd user service on Linux. Both run as you,
// start at login and restart it if it dies; no root needed.
type service struct {
	file, logPath string
	body          func(exe string) []byte
	load          func() error // start it from file
	unload        func()       // stop it; fine if it wasn't running
	loaded        func() bool
	removed       func() // after file is deleted
	status        func() bool
	tip           func() // printed after an install
}

func newService() (service, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return service{}, err
	}
	switch runtime.GOOS {
	case "darwin":
		return launchdService(home), nil
	case "linux":
		return systemdService(home)
	}
	return service{}, fmt.Errorf("daemon install works on macOS and Linux; on %s run `postr run` under your own service manager", runtime.GOOS)
}

// logPath is where the scheduler's log goes.
func logPath() string {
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

func launchdService(home string) service {
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	target := domain + "/" + agentLabel
	s := service{
		file:    filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist"),
		logPath: logPath(),
		unload:  func() { exec.Command("launchctl", "bootout", target).Run() },
		loaded:  func() bool { return exec.Command("launchctl", "print", target).Run() == nil },
		removed: func() {},
		tip:     func() {},
	}
	s.body = func(exe string) []byte { return agentPlist(exe, s.logPath) }
	s.load = func() error {
		if out, err := exec.Command("launchctl", "bootstrap", domain, s.file).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl bootstrap: %v: %s", err, out)
		}
		return nil
	}
	s.status = func() bool {
		out, err := exec.Command("launchctl", "print", target).CombinedOutput()
		if err != nil {
			return false
		}
		for _, line := range strings.Split(string(out), "\n") {
			l := strings.TrimSpace(line)
			if strings.HasPrefix(l, "state =") || strings.HasPrefix(l, "pid =") ||
				strings.HasPrefix(l, "last exit code =") || strings.HasPrefix(l, "program =") {
				fmt.Println(l)
			}
		}
		return true
	}
	return s
}

// cmdDaemon installs, removes or reports on the scheduler service.
func cmdDaemon(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: postr daemon install|uninstall|status")
	}
	svc, err := newService()
	if err != nil {
		return err
	}

	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("daemon install", flag.ExitOnError)
		force := fs.Bool("force", false, "install even over a newer build, and don't wait for a post in progress")
		parse(fs, args[1:])
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if exe, err = agentExe(exe); err != nil {
			return err
		}
		return installService(svc, exe, *force)

	case "uninstall":
		release, err := quiesce(false)
		defer release()
		if err != nil {
			return err
		}
		svc.unload()
		if err := os.Remove(svc.file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		svc.removed()
		fmt.Println("uninstalled")
		return nil

	case "status":
		if !svc.status() {
			fmt.Println("not loaded")
			return nil
		}
		// the service manager knows the binary path, not which build is behind it
		if st, ok := status.Daemon(); ok && status.PIDAlive(st.PID) {
			fmt.Printf("version = %s\n", st.Label())
		}
		return nil
	}
	return fmt.Errorf("unknown daemon command %q", args[0])
}

// installService writes the service file and (re)starts the scheduler, without
// cutting off a post that's going out and without downgrading it by accident.
func installService(svc service, exe string, force bool) error {
	old, running := status.Daemon()
	running = running && status.PIDAlive(old.PID)
	if running && !force {
		if c, ok := cmpVersion(version, old.Version); ok && c < 0 {
			return fmt.Errorf("the scheduler is running %s and this is %s, an older build. To go back anyway: postr daemon install --force", old.Version, version)
		}
	}
	release, err := quiesce(force)
	defer release()
	if err != nil {
		return err
	}
	for _, d := range []string{filepath.Dir(svc.file), filepath.Dir(svc.logPath)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(svc.file, svc.body(exe), 0o644); err != nil {
		return err
	}
	status.MarkPlannedRestart()
	// stop first so reinstalling picks up a new binary path
	svc.unload()
	// stopping returns before the job is gone, and starting over it fails
	waitUnloaded(svc.loaded, 10*time.Second, 200*time.Millisecond)
	release() // the new scheduler must not start out holding
	if err := svc.load(); err != nil {
		return err
	}
	now, ok := waitStarted(old.PID, 15*time.Second)
	if !ok {
		return fmt.Errorf("installed %s but the scheduler didn't report in within 15s. Check %s", svc.file, svc.logPath)
	}
	from := ""
	if running && old.Label() != now.Label() {
		from = fmt.Sprintf(", was %s", old.Label())
	}
	fmt.Printf("installed %s\nbinary:    %s\nscheduler: %s running, pid %d%s\nlogs:      %s\n", svc.file, exe, now.Label(), now.PID, from, svc.logPath)
	if now.Label() != fullVersion() {
		fmt.Printf("note: the scheduler runs %s but this binary is %s; %s may point at another build\n", now.Label(), fullVersion(), exe)
	}
	svc.tip()
	return nil
}

// quiesce asks the running scheduler to start nothing new, then waits for a
// post already going out to finish. release lifts the hold; call it always.
func quiesce(force bool) (release func(), err error) {
	p, err := config.Path("install.json")
	if err != nil {
		return func() {}, err
	}
	status.WriteJSON(p, time.Now())
	release = func() { os.Remove(p) }
	if force {
		return release, nil
	}
	const limit = 10 * time.Minute
	said := false
	for deadline := time.Now().Add(limit); ; time.Sleep(time.Second) {
		m, busy := status.Publishing(time.Now())
		if !busy {
			return release, nil
		}
		if !said {
			fmt.Printf("waiting for the scheduler to finish posting %s\n", m.What)
			said = true
		}
		if time.Now().After(deadline) {
			return release, fmt.Errorf("still posting %s after %s; try again later, or --force to restart it anyway", m.What, limit)
		}
	}
}

// installing is the engine's Hold hook: a reinstall is in progress. A mark
// older than 15 minutes was left by an install that died.
func installing() bool {
	var at time.Time
	return status.ReadJSON("install.json", &at) && time.Since(at) < 15*time.Minute
}

// waitStarted waits for a scheduler other than oldPID to write its state.
func waitStarted(oldPID int, timeout time.Duration) (status.State, bool) {
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if s, ok := status.Daemon(); ok && s.PID != oldPID && status.PIDAlive(s.PID) {
			return s, true
		}
	}
	return status.State{}, false
}

// agentExe is the binary path the LaunchAgent should run.
func agentExe(exe string) (string, error) {
	// Homebrew's Cellar path changes with every upgrade and the old one is
	// cleaned up, so keep the stable bin/ link for a brew install
	if real, err := filepath.EvalSymlinks(exe); err == nil && !strings.Contains(real, "/Cellar/") {
		exe = real
	}
	if strings.Contains(exe, "go-build") {
		return "", errors.New("this is a temporary `go run` binary; build one first: go build -o ~/.local/bin/postr ./cmd/postr")
	}
	return exe, nil
}

// waitUnloaded polls until loaded says no or timeout passes. False means it
// was still loaded at the end.
func waitUnloaded(loaded func() bool, timeout, every time.Duration) bool {
	for deadline := time.Now().Add(timeout); ; time.Sleep(every) {
		if !loaded() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
	}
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
	fmt.Fprintf(&env, "\t\t<key>PATH</key><string>%s</string>\n", esc(agentPath()))
	for _, k := range []string{"POSTR_HOME", "POSTR_LINKEDIN_VERSION", "POSTR_NOTIFY", "POSTR_WEBHOOK"} {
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

// agentPath builds the daemon's PATH. launchd's default has no Homebrew dirs, so
// cloudflared and devtunnel aren't found. Copying the shell's whole PATH would freeze whatever
// junk is in it, so take the dirs the tools live in now plus the usual prefixes.
func agentPath() string {
	var dirs []string
	seen := map[string]bool{}
	add := func(d string) {
		if d != "" && !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	for _, tool := range []string{"cloudflared", "devtunnel", "ffmpeg"} {
		if p, err := exec.LookPath(tool); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				add(filepath.Dir(abs))
			}
		}
	}
	home, _ := os.UserHomeDir()
	brew := "/opt/homebrew/bin"
	if runtime.GOOS == "linux" {
		brew = "/home/linuxbrew/.linuxbrew/bin"
	}
	for _, d := range []string{brew, filepath.Join(home, ".local", "bin"), "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		add(d)
	}
	return strings.Join(dirs, ":")
}

// desktopNotify shows a macOS notification. Title and message go in as argv,
// never spliced into the script, so post text can't inject AppleScript.
// The notify setting (or POSTR_NOTIFY) set to off keeps it to the log; the
// webhook, if set, gets it either way.
func desktopNotify(title, msg string) {
	log.Printf("%s: %s", title, msg)
	webhookNotify(title, msg)
	if settingValue("notify") == "off" {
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

// crashLoopGuard pauses every account with queued posts when the scheduler keeps
// restarting. launchd brings a crashed scheduler straight back, and a crash right
// after a post goes live would otherwise repeat that post every few seconds.
func crashLoopGuard(store *queue.Store, now time.Time) {
	const window, limit = 5 * time.Minute, 4 // 4 starts is 3 restarts
	if status.PlannedRestart(now) {
		log.Printf("planned restart, not counted by the crash loop guard")
		return
	}
	p, err := config.Path("starts.json")
	if err != nil {
		return
	}
	var starts []time.Time
	if data, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(data, &starts)
	}
	recent := []time.Time{now}
	for _, t := range starts {
		if now.Sub(t) < window {
			recent = append(recent, t)
		}
	}
	tripped := len(recent) >= limit
	if tripped {
		recent = nil // start counting again once someone has looked
	}
	if data, err := json.Marshal(recent); err == nil {
		_ = os.WriteFile(p, data, 0o600)
	}
	if !tripped {
		return
	}
	jobs, err := store.List()
	if err != nil {
		log.Printf("crash loop: can't read the queue: %v", err)
		return
	}
	paused, _ := queue.Paused()
	var held []string
	for _, j := range jobs {
		if j.Status != queue.Pending {
			continue
		}
		for _, a := range j.Accounts() {
			if _, ok := paused[a]; ok {
				continue
			}
			if _, err := queue.SetPaused(a, true); err == nil {
				paused[a] = now
				held = append(held, a)
			}
		}
	}
	desktopNotify("Scheduler keeps crashing", fmt.Sprintf("restarted %d times in %s, paused %s. Check %s, then postr queue resume", limit-1, window, strings.Join(held, ", "), logPath()))
}
