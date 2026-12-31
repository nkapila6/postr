package main

// Queued posts live in postr's queue, not on Instagram or LinkedIn (neither
// API can hold a post for later), so the platform tabs mix them in on top of
// what the API returns.

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/service"
	"github.com/nkapila6/postr/internal/status"
	"github.com/nkapila6/postr/internal/youtube"
)

// queuedFor lists jobs still to go out for one account, soonest first.
func (m *app) queuedFor(platform, account string) []*queue.Job {
	var out []*queue.Job
	for _, j := range m.jobs {
		if j.Status == queue.Done || !j.Spec.Has(platform) {
			continue
		}
		if _, sent := j.Results[platform]; sent {
			continue
		}
		s := j.Spec
		switch platform {
		case "instagram":
			if s.Instagram == nil || s.Instagram.Account != account {
				continue
			}
		case "linkedin":
			if s.LinkedIn == nil || or(s.LinkedIn.Account, "me") != account {
				continue
			}
		}
		out = append(out, j)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].At.Before(out[b].At) })
	return out
}

func jobText(j *queue.Job, platform string) string {
	switch {
	case platform == "instagram" && j.Spec.Instagram != nil:
		return j.Spec.Instagram.Caption
	case platform == "linkedin" && j.Spec.LinkedIn != nil:
		return j.Spec.LinkedIn.Text
	}
	return status.JobLabel(j)
}

// jobActions is what can be done to a queued or finished post.
func jobActions(j *queue.Job) []string {
	if j.ID == goingOut() {
		return []string{"Back"} // the scheduler is sending it
	}
	if j.Status == queue.Done {
		return []string{"Post again", "Duplicate as draft", "Back"}
	}
	if j.Status == queue.Draft {
		return []string{"Schedule", "Edit text", "Duplicate as draft", "Cancel this post", "Back"}
	}
	a := []string{"Change time", "Edit text"}
	if j.Status == queue.Failed || j.Attempts > 0 {
		a = append(a, "Retry")
	}
	return append(a, "Move to drafts", "Post again", "Duplicate as draft", "Cancel this post", "Back")
}

func (m *app) jobAction(j *queue.Job, a string) tea.Cmd {
	m.scr = scrMain
	switch a {
	case "Retry":
		return m.retryJob(j)
	case "Change time":
		return m.changeTime(j)
	case "Post again":
		return m.postAgain(j)
	case "Cancel this post":
		return m.cancelJob(j)
	case "Schedule":
		return m.changeTime(j)
	case "Edit text":
		return m.editText(j)
	case "Move to drafts":
		return m.toggleDraft(j, false)
	case "Duplicate as draft":
		return m.queueEdit("copied to drafts: "+status.JobLabel(j), func(s *queue.Store) error {
			sp := j.Spec
			nj := queue.NewJob(&sp)
			nj.ToDraft()
			nj.At = j.At
			return s.Add(nj)
		})
	}
	return nil
}

// editText changes what a waiting post or draft says, for the platforms it
// hasn't reached yet. YouTube text that's already uploaded lives on YouTube.
func (m *app) editText(j *queue.Job) tea.Cmd {
	sent := func(t string) bool { _, ok := j.Results[t]; return ok }
	sp := j.Spec
	var fields []huh.Field
	var ytTitle, ytDesc, igCap, liText string
	if sp.Has("youtube") && sp.YouTube != nil && !sent("youtube") {
		ytTitle, ytDesc = sp.YouTube.Title, or(sp.YouTube.Description, sp.Text)
		fields = append(fields, huh.NewInput().Title("YouTube title").Value(&ytTitle),
			huh.NewText().Title("YouTube description").Lines(5).Value(&ytDesc))
	}
	if sp.Has("instagram") && sp.Instagram != nil && !sent("instagram") {
		igCap = or(sp.Instagram.Caption, sp.Text)
		fields = append(fields, huh.NewText().Title("Instagram caption").Lines(8).Value(&igCap))
	}
	if sp.Has("linkedin") && sp.LinkedIn != nil && !sent("linkedin") {
		liText = or(sp.LinkedIn.Text, sp.Text)
		fields = append(fields, huh.NewText().Title("LinkedIn text").Lines(8).Value(&liText))
	}
	if len(fields) == 0 {
		m.flash = "every platform on this post already has it; change it there"
		return nil
	}
	return m.showForm("Edit text", scrMain, func() tea.Cmd {
		return m.queueEdit("saved: "+status.JobLabel(j), func(s *queue.Store) error {
			return s.Edit(j.ID, func(x *queue.Job) error {
				if x.Spec.YouTube != nil && ytTitle != "" {
					x.Spec.YouTube.Title, x.Spec.YouTube.Description = ytTitle, ytDesc
				}
				if x.Spec.Instagram != nil && igCap != "" {
					x.Spec.Instagram.Caption = igCap
				}
				if x.Spec.LinkedIn != nil && liText != "" {
					x.Spec.LinkedIn.Text = liText
				}
				x.Updated = time.Now()
				return nil
			})
		})
	}, huh.NewGroup(fields...))
}

const whenHelp = `"2026-12-16 10:00", "tomorrow 18:00", "18:00" or "now"`

// changeTime moves a queued post. It only touches the queue file.
func (m *app) changeTime(j *queue.Job) tea.Cmd {
	at := j.At.Local().Format("2006-01-02 15:04")
	return m.showForm("Change time", scrMain, func() tea.Cmd {
		t, _ := folder.ParseWhen(at, time.Now())
		return m.queueEdit("moved to "+t.Format("Mon Jan 02 15:04")+": "+status.JobLabel(j), func(s *queue.Store) error {
			moved, err := scheduleJobs(s, t, func(x *queue.Job) bool { return x.ID == j.ID })
			if err == nil {
				retimeMoved(moved)
			}
			return err
		})
	}, huh.NewGroup(huh.NewInput().Title("Post at").Description(status.JobLabel(j)+"\n"+whenHelp).Value(&at).Validate(validWhen)))
}

// postAgain queues a copy of a post, for a post that went out or one you
// want twice. Like any new post it goes through the review.
func (m *app) postAgain(j *queue.Job) tea.Cmd {
	at := time.Now().Add(time.Hour).Truncate(time.Hour).Format("2006-01-02 15:04")
	return m.showForm("Post again", scrMain, func() tea.Cmd {
		t, _ := folder.ParseWhen(at, time.Now())
		spec := j.Spec
		spec.At = &t
		facts := []string{m.fact("when", whenText(&t)), m.fact("to", strings.Join(spec.Targets, ", ")), m.fact("copy of", j.ID)}
		return m.review(review{
			title: "Queue again: " + status.JobLabel(j), facts: facts, body: jobText(j, spec.Targets[0]), spec: &spec, back: scrMain,
			edit: func() tea.Cmd { return m.postAgain(j) },
			dry:  func(ctx context.Context) []check { return specChecks(ctx, &spec, &t) },
			send: func() tea.Cmd {
				nj := queue.NewJob(&spec)
				return m.queueEdit(fmt.Sprintf("queued again for %s", t.Format("Mon Jan 02 15:04")), func(s *queue.Store) error { return s.Add(nj) })
			},
		})
	}, huh.NewGroup(huh.NewInput().Title("Post at").Description(status.JobLabel(j)+"\n"+whenHelp).Value(&at).Validate(validWhen)))
}

// scheduler is daemonRunning, checked at most every 10 seconds: View runs on
// every mouse move and launchctl isn't free.
func (m *app) scheduler() (bool, bool) {
	if time.Since(m.schedAt) > 10*time.Second {
		m.schedOK, m.schedKnown = service.Running()
		m.schedAt = time.Now()
		m.schedLabel = ""
		if st, ok := status.Daemon(); ok && m.schedOK && status.PIDAlive(st.PID) {
			m.schedLabel = st.Label()
		}
	}
	return m.schedOK, m.schedKnown
}

func (m *app) waiting() int {
	n := 0
	for _, j := range m.jobs {
		if j.Status == queue.Pending {
			n++
		}
	}
	return n
}

// nextPost is the header's "next: who in 3h", the soonest queued post or
// scheduled video.
func (m *app) nextPost() string {
	// what's going out right now beats what's next. Read every 2s at most:
	// View runs on every mouse move
	if time.Since(m.postingAt) > 2*time.Second {
		m.posting, m.postingAt = "", time.Now()
		if p, ok := status.Publishing(time.Now()); ok {
			m.posting = p.What
		}
	}
	if m.posting != "" {
		what := m.posting
		if r := []rune(what); len(r) > 60 {
			what = string(r[:60]) + "..."
		}
		return m.st.accent.Render("posting ") + m.st.muted.Render(what+"   ")
	}
	var at time.Time
	var who string
	for _, it := range m.timeline() {
		if (it.state == "queued" || it.state == "scheduled") && it.at.After(time.Now()) && (at.IsZero() || it.at.Before(at)) {
			at, who = it.at, it.account
		}
	}
	if at.IsZero() {
		return ""
	}
	return m.st.muted.Render("next ") + m.st.accent.Render(who) + m.st.muted.Render(" "+rel(at)+"   ")
}

// qrow is one Queue tab row: a job postr sends, or a video YouTube will
// publish by itself (read-only here).
type qrow struct {
	job *queue.Job
	vid *youtube.Video
	acc string
	at  time.Time
}

// queueRows merges YouTube's scheduled videos into the waiting part of the
// queue, by time. Finished jobs stay at the end.
func (m *app) queueRows() []qrow {
	var wait, drafts, rest, yt []qrow
	for _, j := range m.jobs {
		switch j.Status {
		case queue.Pending:
			wait = append(wait, qrow{job: j, at: j.At})
		case queue.Draft:
			drafts = append(drafts, qrow{job: j, at: j.At})
		default:
			rest = append(rest, qrow{job: j, at: j.At})
		}
	}
	for acc, vids := range m.ytVids {
		for i := range vids {
			if v := &vids[i]; v.Scheduled() {
				t, _ := time.Parse(time.RFC3339, v.PublishAt)
				yt = append(yt, qrow{vid: v, acc: acc, at: t})
			}
		}
	}
	all := append(wait, yt...)
	sort.SliceStable(all, func(a, b int) bool { return all[a].at.Before(all[b].at) })
	sort.SliceStable(drafts, func(a, b int) bool { return drafts[a].at.Before(drafts[b].at) })
	all = append(append(all, drafts...), rest...)
	if m.qAcct == "" && m.qState == "" {
		return all
	}
	out := all[:0:0]
	for _, r := range all {
		if m.qAcct != "" && !slices.Contains(r.accounts(), m.qAcct) {
			continue
		}
		if m.qState != "" && r.state() != m.qState {
			continue
		}
		out = append(out, r)
	}
	return out
}

func (r qrow) accounts() []string {
	if r.vid != nil {
		return []string{"youtube:" + r.acc}
	}
	return r.job.Accounts()
}

// state is the queue filter a row falls under.
func (r qrow) state() string {
	if r.vid != nil {
		return "waiting"
	}
	switch r.job.Status {
	case queue.Pending:
		return "waiting"
	case queue.Draft:
		return "drafts"
	case queue.Done:
		return "posted"
	}
	return "needs you"
}

var qStates = []string{"", "waiting", "drafts", "needs you", "posted"}

// cycleQAcct steps the queue's account filter through every account in the queue.
func (m *app) cycleQAcct() {
	seen := map[string]bool{}
	accts := []string{""}
	for _, j := range m.jobs {
		for _, a := range j.Accounts() {
			if !seen[a] {
				seen[a] = true
				accts = append(accts, a)
			}
		}
	}
	for acc := range m.ytVids {
		if a := "youtube:" + acc; !seen[a] {
			seen[a] = true
			accts = append(accts, a)
		}
	}
	sort.Strings(accts[1:])
	i := slices.Index(accts, m.qAcct)
	m.qAcct = accts[(i+1)%len(accts)]
	m.sel[tabQueue] = 0
}

func (m *app) cycleQState() {
	i := slices.Index(qStates, m.qState)
	m.qState = qStates[(i+1)%len(qStates)]
	m.sel[tabQueue] = 0
}

// toggleDraft moves the marked posts (or the one under the cursor) between
// drafts and the schedule. A draft goes back at its old time, or in an hour
// if that's gone by.
func (m *app) toggleDraft(j *queue.Job, marks bool) tea.Cmd {
	var js []*queue.Job
	if marks {
		js = m.targets()
	}
	if len(js) == 0 && j != nil {
		js = []*queue.Job{j}
	}
	if len(js) == 0 {
		return nil
	}
	ids := map[string]bool{}
	for _, x := range js {
		ids[x.ID] = true
	}
	pick := func(x *queue.Job) bool { return ids[x.ID] }
	m.marked = nil
	if js[0].Status == queue.Draft {
		at := js[0].At
		if at.Before(time.Now().Add(time.Minute)) {
			at = time.Now().Add(time.Hour).Truncate(time.Hour)
		}
		return m.queueEdit(fmt.Sprintf("%s back on the schedule, %s", plural(len(js), "post"), at.Local().Format("Mon Jan 02 15:04")), func(s *queue.Store) error {
			moved, err := scheduleJobs(s, at, func(x *queue.Job) bool { return pick(x) && x.Status == queue.Draft })
			if err == nil {
				retimeMoved(moved)
			}
			return err
		})
	}
	return m.queueEdit(fmt.Sprintf("%s moved to drafts; the scheduler skips them", plural(len(js), "post")), func(s *queue.Store) error {
		moved, err := draftJobs(s, pick)
		if err == nil {
			retimeMoved(moved)
		}
		return err
	})
}

// selJob is the job under the cursor on the Queue tab, nil on a YouTube row.
func (m *app) selJob() *queue.Job {
	rows := m.queueRows()
	if i := m.sel[tabQueue]; i < len(rows) {
		return rows[i].job
	}
	return nil
}

func (m *app) openQRow(r qrow) {
	if r.job != nil {
		m.jobDetail(r.job)
		return
	}
	if c, err := m.ytClient(r.acc); err == nil {
		m.yt = c
		m.openVideo(*r.vid)
	}
}
