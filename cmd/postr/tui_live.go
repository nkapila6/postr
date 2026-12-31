package main

// The TUI watches postr's state files and reloads when the scheduler (or
// another postr) changes them, so posts going out show up without a restart.

import (
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

type liveMsg struct{}

// a stat every 2s costs nothing; the files are only read when one changed
func liveTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return liveMsg{} })
}

type liveState struct {
	mods    map[string]time.Time
	posting string // job being posted, to notice when one starts
}

func fileMod(name string) time.Time {
	p, err := config.Path(name)
	if err != nil {
		return time.Time{}
	}
	fi, err := os.Stat(p)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// onLive reloads whatever changed and says when a post starts going out.
func (m *app) onLive() tea.Cmd {
	cmds := []tea.Cmd{liveTick()}
	first := m.live.mods == nil
	if first {
		m.live.mods = map[string]time.Time{}
	}
	changed := false
	for _, f := range []string{"queue.json", "history.jsonl"} {
		if t := fileMod(f); !t.Equal(m.live.mods[f]) {
			m.live.mods[f] = t
			changed = changed || !first // Init already loaded everything
		}
	}
	m.postingAt = time.Time{} // make the header read publishing.json again
	if p, ok := status.Publishing(time.Now()); ok {
		if p.Job != m.live.posting {
			m.flash = "posting now: " + p.What
		}
		m.live.posting = p.Job
	} else {
		m.live.posting = ""
	}
	if changed {
		cmds = append(cmds, loadJobs, loadHome(m.dir))
	}
	return tea.Batch(cmds...)
}

// settled compares two reads of the queue, says what went out or failed in
// between, and refreshes those accounts' post lists.
func (m *app) settled(old, now []*queue.Job) tea.Cmd {
	was := map[string]string{}
	for _, j := range old {
		was[j.ID] = j.Status
	}
	var cmds []tea.Cmd
	for _, j := range now {
		if was[j.ID] != queue.Pending || j.Status == queue.Pending {
			continue
		}
		switch j.Status {
		case queue.Done:
			link := ""
			for _, t := range j.Spec.Targets {
				if e, ok := history.Posted(j.ID, t); ok && e.URL != "" {
					link = "  " + e.URL
					break
				}
			}
			m.flash = "posted " + status.JobWhat(j) + link
		case queue.Failed:
			m.flash = fmt.Sprintf("failed %s: postr queue ls, then retry", status.JobWhat(j))
		}
		for _, key := range j.Accounts() {
			for _, a := range m.home.accounts {
				if a.platform+":"+a.name == key {
					cmds = append(cmds, m.loadAcc(a, true))
				}
			}
		}
	}
	return tea.Batch(cmds...)
}
