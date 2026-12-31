package main

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

var (
	qState   = ui.NewSignal(0)  // an index into qStates
	qAcct    = ui.NewSignal("") // "", "p:instagram", or "instagram:podcast"
	qSearch  = ui.NewSignal("")
	qConfirm = ui.NewSignal("") // job id waiting for a second click on Cancel
	flash    = ui.NewSignal("")

	// picked rows for the bulk bar; the signal says when the set changed
	picked      = map[string]bool{}
	pickRev     = ui.NewSignal(0)
	bulkConfirm = ui.NewSignal(false) // the bulk bar asking before removing
)

var qStates = []string{"", "waiting", "drafts", "needs", "posted"}

func togglePick(id string) {
	if picked[id] {
		delete(picked, id)
	} else {
		picked[id] = true
	}
	pickRev.Set(pickRev.Peek() + 1)
}

func clearPicks() {
	clear(picked)
	pickRev.Set(pickRev.Peek() + 1)
}

func pickedIDs() []string {
	var ids []string
	for _, j := range get().jobs {
		if picked[j.ID] {
			ids = append(ids, j.ID)
		}
	}
	return ids
}

// jobState is the filter a job falls under.
func jobState(j *queue.Job) string {
	switch {
	case j.Status == queue.Draft:
		return "drafts"
	case j.Status == queue.Failed || j.Duplicate && j.Status != queue.Done:
		return "needs"
	case j.Status == queue.Pending:
		return "waiting"
	}
	return "posted"
}

func acctOptions(d snap) ([]string, map[string]string) {
	opts := []string{""}
	names := map[string]string{"": "All accounts"}
	seen := map[string]bool{}
	for _, p := range []string{"youtube", "instagram", "linkedin"} {
		opts = append(opts, "p:"+p)
		names["p:"+p] = "All " + platformName[p]
	}
	add := func(p, a string) {
		k := p + ":" + a
		if !seen[k] {
			seen[k] = true
			opts = append(opts, k)
			names[k] = a + "  (" + platformShort(p) + ")"
		}
	}
	for _, a := range d.accts {
		add(a.Platform, a.Name)
	}
	for _, j := range d.jobs {
		add(jobPlatform(j), jobAccount(j))
	}
	return opts, names
}

// edit changes the queue the way the CLI does, through the locked store, and
// reloads at once instead of waiting for the next tick.
func edit(rev *ui.Signal[int], done string, fn func(*queue.Store) error) {
	store, err := queue.Open()
	var before []*queue.Job
	if err == nil {
		before, _ = store.List()
		err = fn(store)
	}
	if err != nil {
		flash.Set("couldn't: " + err.Error())
	} else {
		after, _ := store.List()
		lastUndo.Set(queue.Diff(done, before, after))
		flash.Set(done)
	}
	update(loadLocal)
	rev.Set(rev.Peek() + 1)
}

func queuePage(rev *ui.Signal[int]) {
	d := get()
	opts, names := acctOptions(d)
	ui.Row().Style(rowS, s.Gap(10)).Children(func() {
		ui.Segmented(qState, "All", "Waiting", "Drafts", "Needs you", "Posted").Style(s.Width(s.MaxContent))
		ui.SelectNamed(qAcct, opts, func(v string) string { return names[v] }).Label("Account").Style(s.Width(210))
		search := ui.TextInput(qSearch).Label("Search").Placeholder("Search posts").Style(s.Width(200))
		if focusSearch {
			focusSearch = false
			search.Focus()
		}
		ui.Spacer()
		flashLine(rev)
		btn("New draft", true, func() { startDraft("") }).Tooltip("or drop a video or picture on the window")
	})
	bulkBar(rev)
	ui.Dynamic(func() {
		st, ac, q := qStates[qState.Get()], qAcct.Get(), strings.ToLower(strings.TrimSpace(qSearch.Get()))
		want := func(j *queue.Job) bool {
			if st != "" && jobState(j) != st {
				return false
			}
			if p, ok := strings.CutPrefix(ac, "p:"); ok {
				if !j.Spec.Has(p) {
					return false
				}
			} else if ac != "" && !slices.Contains(j.Accounts(), ac) {
				return false
			}
			return q == "" || strings.Contains(strings.ToLower(status.JobLabel(j)+" "+j.Spec.Text+" "+j.ID), q)
		}
		var stuck, pending, drafts, done []*queue.Job
		cut := time.Now().AddDate(0, 0, -7)
		for _, j := range d.jobs {
			if !want(j) {
				continue
			}
			switch jobState(j) {
			case "needs":
				stuck = append(stuck, j)
			case "waiting":
				pending = append(pending, j)
			case "drafts":
				drafts = append(drafts, j)
			default:
				// the posted list keeps to a week unless you asked for it
				if st == "posted" || j.Updated.After(cut) {
					done = append(done, j)
				}
			}
		}
		shown := 0
		if len(stuck) > 0 {
			shown++
			card(0, func() {
				cardHead("Needs you", plural(len(stuck), "post", "posts"))
				for _, j := range stuck {
					qRow(d, j, rev)
				}
			})
		}
		if len(pending) > 0 || st == "" || st == "waiting" {
			shown++
			card(0, func() {
				cardHead("Waiting", plural(len(pending), "post", "posts"))
				if len(pending) == 0 {
					empty("Nothing waiting. Schedule a folder with postr in a terminal, or a draft from here.")
				}
				day := ""
				for _, j := range pending {
					if k := dayKey(j.At); k != day {
						day = k
						ui.Text(dayLabel(j.At)).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(faint), s.LetterSpacing(0.4), s.Padding(10, 0, 2, 0))
					}
					qRow(d, j, rev)
				}
			})
		}
		if len(drafts) > 0 || st == "drafts" {
			shown++
			card(0, func() {
				cardHead("Drafts", plural(len(drafts), "draft", "drafts")+", never posted until you schedule them")
				if len(drafts) == 0 {
					empty("No drafts. postr post FILE --draft, or Move to drafts on any waiting post.")
				}
				for _, j := range drafts {
					qRow(d, j, rev)
				}
			})
		}
		if len(done) > 0 {
			shown++
			title := "Posted this week"
			if st == "posted" {
				title = "Posted"
			}
			card(0, func() {
				cardHead(title, plural(len(done), "post", "posts"))
				for i := len(done) - 1; i >= 0; i-- {
					qRow(d, done[i], rev)
				}
			})
		}
		if shown == 0 {
			card(0, func() { empty("Nothing matches these filters.") })
		}
	})
}

// bulkBar shows once rows are picked.
func bulkBar(rev *ui.Signal[int]) {
	ui.Dynamic(func() {
		pickRev.Get()
		ids := pickedIDs()
		if len(ids) == 0 {
			return
		}
		by := ui.NewSignal("1d")
		ui.Row().Style(rowS, s.Gap(8), s.Padding(8, 12), s.Radius(10), s.Background(brand.Alpha(0.10)), s.BorderWidth(1), s.BorderColor(brand.Alpha(0.35))).Children(func() {
			ui.Text(plural(len(ids), "post", "posts")+" picked").Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(ink))
			ui.Spacer()
			ui.Text("move by").Style(small)
			ui.TextInput(by).Label("Move by").Style(s.Width(64))
			btn("Move", false, func() {
				args := append([]string{"queue", "move"}, ids...)
				clearPicks()
				postr(rev, "moved "+plural(len(ids), "post", "posts")+" by "+by.Peek(), append(args, "--by", by.Peek())...)
			})
			btn("To drafts", false, func() {
				clearPicks()
				postr(rev, plural(len(ids), "post", "posts")+" moved to drafts", append([]string{"queue", "draft"}, ids...)...)
			})
			ui.Dynamic(func() {
				if bulkConfirm.Get() {
					btn("Remove "+plural(len(ids), "post", "posts"), true, func() {
						bulkConfirm.Set(false)
						clearPicks()
						edit(rev, "removed "+plural(len(ids), "post", "posts"), func(st *queue.Store) error {
							return st.Update(func(jobs []*queue.Job) ([]*queue.Job, error) {
								return slices.DeleteFunc(jobs, func(j *queue.Job) bool {
									return slices.Contains(ids, j.ID) && j.Status != queue.Done
								}), nil
							})
						})
					})
					return
				}
				btn("Remove", false, func() { bulkConfirm.Set(true) })
			})
			btn("Clear", false, func() { bulkConfirm.Set(false); clearPicks() })
		})
	})
}

func dayLabel(t time.Time) string {
	now := time.Now().Local()
	switch dayKey(t) {
	case dayKey(now):
		return "TODAY"
	case dayKey(now.AddDate(0, 0, 1)):
		return "TOMORROW"
	}
	return strings.ToUpper(t.Local().Format("Monday 2 January"))
}

// dragJob is a queue row in flight, dropped on a calendar day.
type dragJob struct{ id string }

// pick is a row's checkbox for the bulk bar.
func pick(id string) {
	on := ui.NewMemo(func() bool { pickRev.Get(); return picked[id] })
	ui.Box().Style(s.Width(18), s.Height(18), s.Radius(5), s.BorderWidth(1.5), s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if on.Get() {
				return s.Of(s.Background(brand), s.BorderColor(brand))
			}
			return s.Of(s.BorderColor(faint))
		})).OnClick(func() { togglePick(id) }).Label("pick").Children(func() {
		ui.Show(on.Get, func() {
			ui.Text("✓").Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(white), s.Margin(0, 0, 0, 3))
		})
	})
}

func qRow(d snap, j *queue.Job, rev *ui.Signal[int]) {
	plat, acc := jobPlatform(j), jobAccount(j)
	col := acctPalette[accountColor(d.accts, plat, acc)]
	sending := d.postingOK && d.posting.Job == j.ID
	ui.Row().Style(rowS, s.Gap(12), s.Padding(7, 8), s.Radius(10), s.Hover(s.Background(panel2)), s.Cursor(s.CursorPointer)).
		OnClick(func() { openJob.Set(j.ID) }).Tooltip("open, edit or reschedule").Drag(dragJob{j.ID}).Children(func() {
		if j.Status != queue.Done && !sending {
			pick(j.ID)
		} else {
			ui.Box().Style(s.Width(18))
		}
		ui.Text(j.At.Local().Format("15:04")).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(ink), s.Width(44))
		ui.Box().Style(s.Width(34), s.Height(34), s.Radius(8)).Draw(thumbTile(col, jobVideo(j)))
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
			ui.Text(jobText(j)).Style(body, s.SingleLine(true))
			ui.Row().Style(rowS, s.Gap(6)).Children(func() {
				dot(col, 6)
				ui.Text(acc).Style(small)
				ui.Text(platformShort(plat)).Style(tiny)
				if j.Status == queue.Done {
					for _, r := range j.Results {
						if r.URL != "" {
							ui.Text(r.URL).Style(tiny, s.SingleLine(true))
							break
						}
					}
				}
			})
			if j.Status == queue.Failed || j.Duplicate {
				for _, e := range j.Errors {
					ui.Text(e).Style(s.FontSize(11.5), s.TextColor(bad), s.MaxLines(2))
					break
				}
				if j.Duplicate && len(j.Errors) == 0 {
					ui.Text("held: the same post is already up").Style(s.FontSize(11.5), s.TextColor(warn))
				}
			}
		})
		if _, ok := d.paused[plat+":"+acc]; ok && j.Status == queue.Pending {
			chip("paused", warn, warnBg)
		}
		switch {
		case d.postingOK && d.posting.Job == j.ID:
			chip("posting now", brand, brand.Alpha(0.12))
		case j.Status == queue.Done:
			chip("posted", good, goodBg)
		case j.Status == queue.Failed:
			chip("failed", bad, badBg)
			btn("Retry", true, func() {
				edit(rev, "will retry "+status.JobLabel(j), func(st *queue.Store) error {
					return st.Edit(j.ID, func(j *queue.Job) error { j.Retry(); return nil })
				})
			})
		case j.Duplicate:
			chip("held", warn, warnBg)
			btn("Post anyway", false, func() {
				edit(rev, "will post it anyway: "+status.JobLabel(j), func(st *queue.Store) error {
					return st.Edit(j.ID, func(j *queue.Job) error { j.Retry(); return nil })
				})
			})
		case j.Status == queue.Draft:
			chip("draft", sub, panel2)
		case j.Status == queue.Pending:
			ui.Text(rel(j.At)).Style(small)
		}
		if j.Status != queue.Done && !sending {
			ui.Dynamic(func() {
				if qConfirm.Get() == j.ID {
					btn("Remove it", true, func() {
						qConfirm.Set("")
						edit(rev, "removed "+status.JobLabel(j), func(st *queue.Store) error { return st.Remove(j.ID) })
					})
					btn("Keep", false, func() { qConfirm.Set("") })
				} else {
					btn("Cancel", false, func() { qConfirm.Set(j.ID) })
				}
			})
		}
	})
}
