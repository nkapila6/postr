package main

// Queue power tools: marking several posts, moving or cancelling them
// together, pausing an account, and undoing the last queue change.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/nkapila6/postr/internal/queue"
)

// undoRec holds the jobs as they were before the last change: nil means the
// change created it.
type undoRec struct {
	label  string
	before map[string]*queue.Job
}

func copyJob(j *queue.Job) *queue.Job {
	b, _ := json.Marshal(j)
	var c queue.Job
	json.Unmarshal(b, &c)
	return &c
}

// diffJobs records what a change touched, for undo.
func diffJobs(label string, before, after []*queue.Job) *undoRec {
	old := map[string]*queue.Job{}
	for _, j := range before {
		old[j.ID] = j
	}
	r := &undoRec{label: label, before: map[string]*queue.Job{}}
	seen := map[string]bool{}
	for _, j := range after {
		seen[j.ID] = true
		o, ok := old[j.ID]
		if !ok {
			r.before[j.ID] = nil
			continue
		}
		a, _ := json.Marshal(j)
		b, _ := json.Marshal(o)
		if string(a) != string(b) {
			r.before[j.ID] = copyJob(o)
		}
	}
	for id, o := range old {
		if !seen[id] {
			r.before[id] = copyJob(o)
		}
	}
	if len(r.before) == 0 {
		return nil
	}
	return r
}

// undo puts the touched jobs back. Anything that has been posted since is
// left alone, so undo can never make a post go out twice.
func (m *app) undo() tea.Cmd {
	r := m.undoLast
	if r == nil {
		m.flash = "nothing to undo"
		return nil
	}
	m.undoLast = nil
	restored, skipped := 0, 0
	store, err := queue.Open()
	if err == nil {
		err = store.Update(func(jobs []*queue.Job) ([]*queue.Job, error) {
			for id, b := range r.before {
				i := slices.IndexFunc(jobs, func(j *queue.Job) bool { return j.ID == id })
				switch {
				case i >= 0 && jobs[i].Status == queue.Done && (b == nil || b.Status != queue.Done):
					skipped++ // went out in the meantime
				case b == nil && i >= 0:
					jobs = slices.Delete(jobs, i, i+1)
					restored++
				case b == nil:
				case i >= 0:
					jobs[i] = b
					restored++
				default:
					jobs = append(jobs, b)
					restored++
				}
			}
			return jobs, nil
		})
	}
	if err != nil {
		return m.fail("Undo", err)
	}
	m.flash = fmt.Sprintf("undid %s (%d post(s))", r.label, restored)
	if skipped > 0 {
		m.flash += fmt.Sprintf(", %d already went out and were left alone", skipped)
	}
	return loadJobs
}

// targets is what a bulk action works on: the marked posts, or the selected one.
func (m *app) targets() []*queue.Job {
	var out []*queue.Job
	for _, j := range m.jobs {
		if m.marked[j.ID] {
			out = append(out, j)
		}
	}
	if j := m.selJob(); len(out) == 0 && j != nil {
		out = append(out, j)
	}
	return out
}

func (m *app) toggleMark() {
	j := m.selJob()
	if j == nil {
		m.flash = "YouTube publishes that one by itself, so it can't be marked"
		return
	}
	if m.marked == nil {
		m.marked = map[string]bool{}
	}
	id := j.ID
	m.marked[id] = !m.marked[id]
	if !m.marked[id] {
		delete(m.marked, id)
	}
	m.sel[tabQueue] = min(len(m.queueRows())-1, m.sel[tabQueue]+1)
}

// markAccount marks every waiting post of the selected post's account.
func (m *app) markAccount() {
	j := m.selJob()
	if j == nil {
		return
	}
	accts := j.Accounts()
	if m.marked == nil {
		m.marked = map[string]bool{}
	}
	n := 0
	for _, j := range m.jobs {
		if j.Status == queue.Pending && slices.Equal(j.Accounts(), accts) {
			m.marked[j.ID] = true
			n++
		}
	}
	m.flash = fmt.Sprintf("marked %d waiting post(s) for %s", n, strings.Join(accts, ", "))
}

func (m *app) moveForm() tea.Cmd {
	js := m.targets()
	if len(js) == 0 {
		return nil
	}
	by := "1d"
	return m.showForm(fmt.Sprintf("Move %d post(s)", len(js)), scrMain, func() tea.Cmd {
		d, _ := parseShift(by)
		ids := map[string]bool{}
		for _, j := range js {
			ids[j.ID] = true
		}
		m.marked = nil
		return m.queueEdit(fmt.Sprintf("moved %d post(s) by %s", len(js), by), func(s *queue.Store) error {
			_, err := shiftJobs(s, d, func(j *queue.Job) bool { return ids[j.ID] })
			return err
		})
	}, huh.NewGroup(huh.NewInput().Title("Move by").
		Description("1d, 2d, -12h, 90m. Every post keeps its order and gap. ctrl+z undoes it.").
		Value(&by).Validate(func(s string) error { _, err := parseShift(s); return err })))
}

func (m *app) cancelMany() tea.Cmd {
	js := m.targets()
	if len(js) <= 1 {
		if len(js) == 1 {
			return m.cancelJob(js[0])
		}
		return nil
	}
	yes := false
	return m.showForm("Cancel posts", scrMain, func() tea.Cmd {
		if !yes {
			return nil
		}
		ids := map[string]bool{}
		for _, j := range js {
			ids[j.ID] = true
		}
		m.marked = nil
		return m.queueEdit(fmt.Sprintf("removed %d post(s)", len(js)), func(s *queue.Store) error {
			return s.Update(func(jobs []*queue.Job) ([]*queue.Job, error) {
				return slices.DeleteFunc(jobs, func(j *queue.Job) bool { return ids[j.ID] && j.Status != queue.Done }), nil
			})
		})
	}, huh.NewGroup(huh.NewConfirm().Title(fmt.Sprintf("Remove %d posts from the queue?", len(js))).
		Description("ctrl+z right after brings them back.").Affirmative("Remove").Negative("Keep").Value(&yes)))
}

// togglePause pauses or resumes an account ("instagram:podcast").
func (m *app) togglePause(acct string) tea.Cmd {
	if since, on := m.paused[acct]; on {
		shift := false
		n := 0
		for _, j := range m.jobs {
			if j.Status == queue.Pending && slices.Contains(j.Accounts(), acct) {
				n++
			}
		}
		d := time.Since(since).Round(time.Minute)
		return m.showForm("Resume "+acct, scrMain, func() tea.Cmd {
			if _, err := queue.SetPaused(acct, false); err != nil {
				return m.fail("Resume", err)
			}
			if !shift {
				m.flash = acct + " resumed; anything overdue goes out on the next check"
				return loadJobs
			}
			return m.queueEdit(fmt.Sprintf("%s resumed, posts pushed back %s", acct, d), func(s *queue.Store) error {
				_, err := shiftJobs(s, d, ofAccount(acct))
				return err
			})
		}, huh.NewGroup(huh.NewConfirm().Title(fmt.Sprintf("Push its %d waiting post(s) back by %s?", n, d)).
			Description("Paused since "+since.Local().Format("Mon Jan 02 15:04")+". No: anything that came due while paused goes out right away.").
			Affirmative("Push back").Negative("Keep times").Value(&shift)))
	}
	if _, err := queue.SetPaused(acct, true); err != nil {
		return m.fail("Pause", err)
	}
	m.flash = acct + " paused: its posts stay queued but nothing goes out. p again to resume."
	return loadJobs
}

// editUpload opens the folder's upload.md in $VISUAL or $EDITOR, and reloads
// the clips when the editor closes.
func (m *app) editUpload() tea.Cmd {
	path := ""
	for _, dir := range []string{m.dir, filepath.Dir(m.dir)} {
		if p := filepath.Join(dir, "upload.md"); fileExists(p) {
			path = p
			break
		}
	}
	if path == "" {
		m.flash = "no upload.md here or in the folder above"
		return nil
	}
	ed := or(os.Getenv("VISUAL"), os.Getenv("EDITOR"))
	if ed == "" {
		ed = "vi"
	}
	args := strings.Fields(ed) // editors like "code -w" come with flags
	c := exec.Command(args[0], append(args[1:], path)...)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		if err != nil {
			return flashMsg("editor: " + err.Error())
		}
		return loadHome(m.dir)()
	})
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// alignForm moves the marked (or selected) posts to the day the same clip
// goes out on another account, keeping each post's time of day.
func (m *app) alignForm() tea.Cmd {
	js := m.targets()
	if len(js) == 0 {
		return nil
	}
	self := map[string]bool{}
	for _, j := range js {
		for _, a := range j.Accounts() {
			p, _, _ := strings.Cut(a, ":")
			self[p] = true
		}
	}
	var opts []huh.Option[string]
	for _, a := range allAccounts() {
		if !self[a.platform] {
			key := a.platform + ":" + a.name
			opts = append(opts, huh.NewOption(accountLabel(key), key))
		}
	}
	if len(opts) == 0 {
		m.flash = "no other platform to line up with"
		return nil
	}
	to := opts[0].Value
	return m.showForm(fmt.Sprintf("Line up %d post(s)", len(js)), scrMain, func() tea.Cmd {
		store, err := queue.Open()
		if err != nil {
			m.flash = err.Error()
			return nil
		}
		all, _ := store.List()
		plan := alignPlan(all, js, to)
		if len(plan) == 0 {
			m.flash = "nothing to move: none of these clips go out on " + accountLabel(to) + " on another day"
			return nil
		}
		note := ""
		for _, a := range js[0].Accounts() {
			if d := sameDay(all, plan, a); len(d) > 0 {
				note = "; busier than usual on " + strings.Join(d, ", ")
			}
		}
		m.marked = nil
		return m.queueEdit(fmt.Sprintf("lined up %d post(s) with %s%s", len(plan), accountLabel(to), note), func(s *queue.Store) error {
			return applyAlign(s, plan)
		})
	}, huh.NewGroup(huh.NewSelect[string]().Title("Line up with").
		Description("Each post moves to the day its clip goes out there, at its own time of day. Posts with no match stay put. ctrl+z undoes it.").
		Options(opts...).Value(&to)))
}
