// Package status holds the small state files the scheduler leaves for every
// front end: what it's posting right now, which build is running, and
// whether the next restart was planned.
package status

import (
	"encoding/json"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/queue"
)

type Mark struct {
	Job     string    `json:"job"`
	What    string    `json:"what"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// A post that takes longer than this is stuck, not posting.
const PublishingStale = 30 * time.Minute

// SetPublishing writes or clears publishing.json for a job going out.
func SetPublishing(j *queue.Job, on bool) (Mark, bool) {
	p, err := config.Path("publishing.json")
	if err != nil {
		return Mark{}, false
	}
	if !on {
		os.Remove(p)
		return Mark{}, false
	}
	m := Mark{Job: j.ID, What: JobWhat(j), PID: os.Getpid(), Started: time.Now()}
	WriteJSON(p, m)
	return m, true
}

// Publishing is what the scheduler is posting right now, if anything. A mark
// left by a dead process or an old one doesn't count.
func Publishing(now time.Time) (Mark, bool) {
	var m Mark
	if !ReadJSON("publishing.json", &m) || m.Job == "" {
		return m, false
	}
	if now.Sub(m.Started) > PublishingStale || !PIDAlive(m.PID) {
		return m, false
	}
	return m, true
}

func JobWhat(j *queue.Job) string {
	return strings.Join(j.Accounts(), ", ") + ": " + JobLabel(j)
}

// JobLabel is "account: first line of the text", or the file name when
// there's no text.
func JobLabel(j *queue.Job) string {
	s := j.Spec
	var who, text, media string
	switch {
	case s.Instagram != nil:
		who, text, media = s.Instagram.Account, s.Instagram.Caption, s.Instagram.Media
	case s.LinkedIn != nil:
		who, text, media = s.LinkedIn.Account, s.LinkedIn.Text, s.LinkedIn.Media
		if who == "" {
			who = s.LinkedIn.As
		}
	case s.YouTube != nil:
		who, text, media = s.YouTube.Account, s.YouTube.Title, s.YouTube.Media
	}
	if strings.TrimSpace(text) == "" {
		text = s.Text // the platform's own text defaults to the spec's
	}
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if first == "" && media != "" && media != "none" {
		first = media[strings.LastIndex(media, "/")+1:]
	}
	if len([]rune(first)) > 48 {
		first = string([]rune(first)[:47]) + "..."
	}
	return who + ": " + first
}

// State is daemon.json: the build the scheduler is running.
type State struct {
	Version string    `json:"version"`
	Commit  string    `json:"commit,omitempty"`
	PID     int       `json:"pid"`
	Exe     string    `json:"exe"`
	Started time.Time `json:"started"`
}

// WriteDaemon records the running build so install and update can tell what
// they're replacing and whether the new one came up.
func WriteDaemon(version string) {
	exe, _ := os.Executable()
	p, err := config.Path("daemon.json")
	if err != nil {
		return
	}
	WriteJSON(p, State{Version: version, Commit: BuildCommit(), PID: os.Getpid(), Exe: exe, Started: time.Now()})
}

func Daemon() (State, bool) {
	var s State
	return s, ReadJSON("daemon.json", &s) && s.PID != 0
}

// Label is how a running scheduler is shown: "v0.0.4 (19d00e7)".
func (s State) Label() string { return WithCommit(s.Version, s.Commit) }

// BuildCommit is the commit this binary was built from, as Go records it for
// any build from a git checkout: 7 characters, "-dirty" with uncommitted
// changes. "" for go install builds, which carry no VCS info.
func BuildCommit() string {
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
	return ShortCommit(rev, dirty)
}

func ShortCommit(rev string, dirty bool) string {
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

// SameBuild compares two labels from WithCommit. One without a commit (a
// build from before postr recorded it) only has its version to go on.
func SameBuild(a, b string) bool {
	va, ca, _ := strings.Cut(a, " (")
	vb, cb, _ := strings.Cut(b, " (")
	if ca == "" || cb == "" {
		return va == vb
	}
	return a == b
}

func WithCommit(v, commit string) string {
	if commit == "" {
		return v
	}
	return v + " (" + commit + ")"
}

// MarkPlannedRestart tells the next scheduler start not to count toward the
// crash loop guard. Reinstalls restart it on purpose.
func MarkPlannedRestart() {
	if p, err := config.Path("restart.json"); err == nil {
		WriteJSON(p, time.Now())
	}
}

// PlannedRestart reports and clears a restart marked in the last 2 minutes.
func PlannedRestart(now time.Time) bool {
	var at time.Time
	if !ReadJSON("restart.json", &at) {
		return false
	}
	if p, err := config.Path("restart.json"); err == nil {
		os.Remove(p)
	}
	return now.Sub(at) >= 0 && now.Sub(at) < 2*time.Minute
}

func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// WriteJSON writes through a temp file so readers never see half a file.
func WriteJSON(path string, v any) {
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

// ReadJSON reads a file in postr's config folder into v.
func ReadJSON(name string, v any) bool {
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
