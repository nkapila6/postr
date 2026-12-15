package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/queue"
)

// Small state files the scheduler leaves for everyone else: what it's posting
// right now, which build is running, and whether the next restart was planned.

type publishingMark struct {
	Job     string    `json:"job"`
	What    string    `json:"what"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// A post that takes longer than this is stuck, not posting.
const publishingStale = 30 * time.Minute

// markPublishing is the engine's Publishing hook.
func markPublishing(j *queue.Job, on bool) {
	p, err := config.Path("publishing.json")
	if err != nil {
		return
	}
	if !on {
		os.Remove(p)
		return
	}
	m := publishingMark{Job: j.ID, What: jobWhat(j), PID: os.Getpid(), Started: time.Now()}
	writeJSON(p, m)
	desktopNotify("Posting", m.What)
}

// currentPublishing is what the scheduler is posting right now, if anything.
// A mark left by a dead process or an old one doesn't count.
func currentPublishing(now time.Time) (publishingMark, bool) {
	var m publishingMark
	if !readJSON("publishing.json", &m) || m.Job == "" {
		return m, false
	}
	if now.Sub(m.Started) > publishingStale || !pidAlive(m.PID) {
		return m, false
	}
	return m, true
}

func jobWhat(j *queue.Job) string {
	return strings.Join(j.Accounts(), ", ") + ": " + jobLabel(j)
}

type daemonState struct {
	Version string    `json:"version"`
	Commit  string    `json:"commit,omitempty"`
	PID     int       `json:"pid"`
	Exe     string    `json:"exe"`
	Started time.Time `json:"started"`
}

// writeDaemonState records the running build so install and update can tell
// what they're replacing and whether the new one came up.
func writeDaemonState() {
	exe, _ := os.Executable()
	p, err := config.Path("daemon.json")
	if err != nil {
		return
	}
	writeJSON(p, daemonState{Version: version, Commit: buildCommit(), PID: os.Getpid(), Exe: exe, Started: time.Now()})
}

// label is how a running scheduler is shown: "v0.0.4 (19d00e7)".
func (s daemonState) label() string { return withCommit(s.Version, s.Commit) }

// buildCommit is the commit this binary was built from, as Go records it for
// any build from a git checkout: 7 characters, "-dirty" with uncommitted
// changes. "" for go install builds, which carry no VCS info.
func buildCommit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var rev string
	var dirty bool
	for _, st := range info.Settings {
		switch st.Key {
		case "vcs.revision":
			rev = st.Value
		case "vcs.modified":
			dirty = st.Value == "true"
		}
	}
	return shortCommit(rev, dirty)
}

func shortCommit(rev string, dirty bool) string {
	if rev == "" {
		return ""
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "-dirty"
	}
	return rev
}

// fullVersion tells apart two builds with the same version number, like a
// release rebuilt in place.
func fullVersion() string { return withCommit(version, buildCommit()) }

// sameBuild compares two labels from withCommit. One without a commit (a
// build from before postr recorded it) only has its version to go on.
func sameBuild(a, b string) bool {
	va, ca, _ := strings.Cut(a, " (")
	vb, cb, _ := strings.Cut(b, " (")
	if ca == "" || cb == "" {
		return va == vb
	}
	return a == b
}

func withCommit(v, commit string) string {
	if commit == "" {
		return v
	}
	return v + " (" + commit + ")"
}

func readDaemonState() (daemonState, bool) {
	var s daemonState
	return s, readJSON("daemon.json", &s) && s.PID != 0
}

// markPlannedRestart tells the next scheduler start not to count toward the
// crash loop guard. Reinstalls restart it on purpose.
func markPlannedRestart() {
	if p, err := config.Path("restart.json"); err == nil {
		writeJSON(p, time.Now())
	}
}

// plannedRestart reports and clears a restart marked in the last 2 minutes.
func plannedRestart(now time.Time) bool {
	var at time.Time
	if !readJSON("restart.json", &at) {
		return false
	}
	if p, err := config.Path("restart.json"); err == nil {
		os.Remove(p)
	}
	return now.Sub(at) >= 0 && now.Sub(at) < 2*time.Minute
}

// pendingSummary is the "what's waiting" line sent when the scheduler starts.
func pendingSummary(jobs []*queue.Job, now time.Time) string {
	var waiting, failed int
	var next *queue.Job
	for _, j := range jobs {
		switch j.Status {
		case queue.Pending:
			waiting++
			if next == nil || j.At.Before(next.At) {
				next = j
			}
		case queue.Failed:
			failed++
		}
	}
	if waiting == 0 && failed == 0 {
		return "nothing waiting"
	}
	msg := fmt.Sprintf("%d waiting", waiting)
	if next != nil {
		when := next.At.Local().Format("Mon 15:04")
		if !next.At.After(now) {
			when = "now (overdue)"
		}
		msg += fmt.Sprintf(", next: %s at %s", strings.Join(next.Accounts(), ", "), when)
	}
	if failed > 0 {
		msg += fmt.Sprintf(", %d failed or held", failed)
	}
	return msg
}

// cmpVersion compares "v1.2.3" style versions. ok is false when either
// isn't one, like a "dev" build.
func cmpVersion(a, b string) (c int, ok bool) {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	if !oka || !okb {
		return 0, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func writeJSON(path string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("%s: %v", path, err)
		return
	}
	os.Rename(tmp, path)
}

func readJSON(name string, v any) bool {
	p, err := config.Path(name)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	return json.Unmarshal(data, v) == nil
}
