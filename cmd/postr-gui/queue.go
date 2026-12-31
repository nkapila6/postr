package main

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

var (
	qFilter  = ui.NewSignal(0)  // All, YouTube, Instagram, LinkedIn
	qConfirm = ui.NewSignal("") // job id waiting for a second click on Cancel
	flash    = ui.NewSignal("")
)

var qPlatforms = []string{"", "youtube", "instagram", "linkedin"}

// edit changes the queue the way the CLI does, through the locked store, and
// reloads at once instead of waiting for the next tick.
func edit(rev *ui.Signal[int], done string, fn func(*queue.Store) error) {
	store, err := queue.Open()
	if err == nil {
		err = fn(store)
	}
	if err != nil {
		flash.Set("couldn't: " + err.Error())
	} else {
		flash.Set(done)
	}
	update(loadLocal)
	rev.Set(rev.Peek() + 1)
}

func queuePage(rev *ui.Signal[int]) {
	d := get()
	ui.Row().Style(rowS, s.Gap(12)).Children(func() {
		ui.Segmented(qFilter, "All", "YouTube", "Instagram", "LinkedIn").Style(s.Width(360))
		ui.Spacer()
		ui.Text(flash).Style(small)
	})
	want := func(j *queue.Job) bool {
		p := qPlatforms[qFilter.Peek()]
		return p == "" || jobPlatform(j) == p
	}
	var stuck, pending, done []*queue.Job
	cut := time.Now().AddDate(0, 0, -7)
	for _, j := range d.jobs {
		if !want(j) {
			continue
		}
		switch {
		case j.Status == queue.Failed || j.Duplicate && j.Status != queue.Done:
			stuck = append(stuck, j)
		case j.Status == queue.Pending:
			pending = append(pending, j)
		case j.Status == queue.Done && j.Updated.After(cut):
			done = append(done, j)
		}
	}
	if len(stuck) > 0 {
		card(0, func() {
			cardHead("Needs you", plural(len(stuck), "post", "posts"))
			for _, j := range stuck {
				qRow(d, j, rev)
			}
		})
	}
	card(0, func() {
		cardHead("Waiting", plural(len(pending), "post", "posts"))
		if len(pending) == 0 {
			empty("Nothing waiting. Schedule a folder with postr in a terminal.")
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
	if len(done) > 0 {
		card(0, func() {
			cardHead("Posted this week", plural(len(done), "post", "posts"))
			for i := len(done) - 1; i >= 0; i-- {
				qRow(d, done[i], rev)
			}
		})
	}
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

func qRow(d snap, j *queue.Job, rev *ui.Signal[int]) {
	plat, acc := jobPlatform(j), jobAccount(j)
	col := acctPalette[accountColor(d.accts, plat, acc)]
	ui.Row().Style(rowS, s.Gap(12), s.Padding(7, 8), s.Radius(10), s.Hover(s.Background(panel2))).Children(func() {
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
		case j.Status == queue.Pending:
			ui.Text(rel(j.At)).Style(small)
		}
		if j.Status != queue.Done {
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
