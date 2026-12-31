package main

// The GUI's picture of postr: local state files re-read every 2s (like the
// TUI), platform numbers fetched in the background and cached on disk. Pages
// read one immutable snapshot; a new one bumps rev and they redraw.

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/accounts"
	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/service"
	"github.com/nkapila6/postr/internal/status"
	"github.com/nkapila6/postr/internal/youtube"
)

type setting struct {
	Key     string   `json:"key"`
	Value   string   `json:"value"`
	From    string   `json:"from"`
	Env     string   `json:"env"`
	Help    string   `json:"help"`
	Choices []string `json:"choices"`
	Free    bool     `json:"free"`
	Section string   `json:"section"`
}

type snap struct {
	accts      []accounts.Account
	jobs       []*queue.Job // every job, soonest first
	paused     map[string]time.Time
	hist       []history.Entry // newest first
	posting    status.Mark
	postingOK  bool
	sched      bool
	schedKnown bool
	daemon     status.State
	daemonOK   bool
	settings   []setting
	settingErr string
	cliOld     string // set when the postr found is too old for this window

	yt         map[string][]youtube.Video
	ig         map[string]feed.IGPosts
	stats      feed.AccountStats
	netErr     map[string]string
	netLoading bool
	netAt      time.Time
}

var (
	mu  sync.Mutex
	cur = snap{yt: map[string][]youtube.Video{}, ig: map[string]feed.IGPosts{}, netErr: map[string]string{}}
)

func get() snap {
	mu.Lock()
	defer mu.Unlock()
	return cur
}

// update changes the snapshot under the lock; the caller bumps rev.
func update(fn func(*snap)) {
	mu.Lock()
	fn(&cur)
	mu.Unlock()
}

func loadLocal(s *snap) {
	s.accts = accounts.List()
	if store, err := queue.Open(); err == nil {
		jobs, _ := store.List()
		sort.SliceStable(jobs, func(a, b int) bool { return jobs[a].At.Before(jobs[b].At) })
		s.jobs = jobs
	}
	s.paused, _ = queue.Paused()
	s.hist, _ = history.List("")
	s.posting, s.postingOK = status.Publishing(time.Now())
	s.daemon, s.daemonOK = status.Daemon()
}

func loadSched(s *snap) { s.sched, s.schedKnown = service.Running() }

// postrBin is the postr next to this binary, or the one on PATH.
func postrBin() string {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		p := filepath.Join(dir, "postr")
		if _, err := os.Stat(p); err == nil {
			return p
		}
		// inside postr.app: postr gui --install writes where the CLI lives
		if b, err := os.ReadFile(filepath.Join(dir, "..", "Resources", "postr-path")); err == nil {
			if p := strings.TrimSpace(string(b)); p != "" {
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}
	}
	if p, err := exec.LookPath("postr"); err == nil {
		return p
	}
	// apps opened from Finder get a bare PATH
	home, _ := os.UserHomeDir()
	for _, p := range []string{"/opt/homebrew/bin/postr", "/usr/local/bin/postr", filepath.Join(home, ".local", "bin", "postr")} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "postr"
}

// the postr commands this window runs
var needCaps = []string{"drafts", "schedule"}

func loadCaps(s *snap) {
	bin := postrBin()
	out, err := exec.Command(bin, "caps").Output()
	have := strings.Fields(string(out))
	for _, c := range needCaps {
		if err != nil || !slices.Contains(have, c) {
			s.cliOld = bin + " is older than this window, so moving and drafting posts won't work. Run postr update."
			return
		}
	}
	s.cliOld = ""
}

func loadSettings(s *snap) {
	out, err := exec.Command(postrBin(), "config", "--json").Output()
	if err != nil {
		s.settingErr = "couldn't run postr config --json; is postr 0.0.8 or newer on PATH?"
		return
	}
	var list []setting
	if json.Unmarshal(out, &list) == nil {
		s.settings, s.settingErr = list, ""
	}
}

func setSetting(key, value string) error {
	out, err := exec.Command(postrBin(), "config", "set", key, value).CombinedOutput()
	if err != nil {
		return &cmdErr{strings.TrimSpace(string(out))}
	}
	return nil
}

type cmdErr struct{ msg string }

func (e *cmdErr) Error() string { return e.msg }

// loadNet fetches post lists and account numbers. Cached answers come back
// at once; force goes to the platforms.
func loadNet(ctx context.Context, accts []accounts.Account, force bool) (map[string][]youtube.Video, map[string]feed.IGPosts, feed.AccountStats, map[string]string) {
	yt := map[string][]youtube.Video{}
	ig := map[string]feed.IGPosts{}
	errs := map[string]string{}
	var lock sync.Mutex
	var wg sync.WaitGroup
	for _, a := range accts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch a.Platform {
			case "youtube":
				c, err := youtube.Open(a.Name)
				if err == nil {
					var vids []youtube.Video
					vids, err = feed.YouTubePosts(ctx, c, a.Name, force)
					lock.Lock()
					yt[a.Name] = vids
					lock.Unlock()
				}
				if err != nil {
					lock.Lock()
					errs[a.Key()] = err.Error()
					lock.Unlock()
				}
			case "instagram":
				hit, err := feed.InstagramPosts(ctx, a.Name, force)
				lock.Lock()
				if err != nil {
					errs[a.Key()] = err.Error()
				} else {
					ig[a.Name] = hit
				}
				lock.Unlock()
			}
		}()
	}
	wg.Wait()
	media := map[string][]instagram.Media{}
	for k, v := range ig {
		media[k] = v.Media
	}
	known := map[string]bool{}
	for _, vids := range yt {
		for _, v := range vids {
			known[v.ID] = true
		}
	}
	return yt, ig, feed.Stats(ctx, force, media, known), errs
}

// fingerprint changes when anything the pages show from local files might
// have: cheap enough to run every 2s.
func fingerprint() string {
	var b strings.Builder
	for _, f := range []string{"queue.json", "history.jsonl", "paused.json", "settings.json", "daemon.json"} {
		if p, err := config.Path(f); err == nil {
			if fi, err := os.Stat(p); err == nil {
				b.WriteString(fi.ModTime().String())
			}
		}
		b.WriteByte('|')
	}
	if m, ok := status.Publishing(time.Now()); ok {
		b.WriteString(m.Job)
	}
	return b.String()
}

// accountColor gives each account a steady colour by its place in the list.
func accountColor(accts []accounts.Account, platform, name string) int {
	for i, a := range accts {
		if a.Platform == platform && a.Name == name {
			return i % len(acctPalette)
		}
	}
	return len(accts) % len(acctPalette)
}
