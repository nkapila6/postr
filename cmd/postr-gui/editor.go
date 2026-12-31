package main

import (
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

var (
	openJob = ui.NewSignal("") // the job id the post dialog shows
	busy    = ui.NewSignal(false)
)

// postr runs the CLI in the background and reloads after. Anything that
// changes a post's time goes this way: YouTube already holds some posts,
// and the CLI is the one place that knows to tell it.
func postr(rev *ui.Signal[int], done string, args ...string) {
	busy.Set(true)
	flash.Set("working...")
	go func() {
		out, err := exec.Command(postrBin(), args...).CombinedOutput()
		uiCtx.Post(func() {
			busy.Set(false)
			msg := done
			if err != nil {
				msg = "couldn't: " + strings.TrimSpace(string(out))
			} else if w := warnings(string(out)); w != "" {
				msg = done + " (" + w + ")"
			}
			flash.Set(msg)
			update(loadLocal)
			rev.Set(rev.Peek() + 1)
		})
	}()
}

func warnings(out string) string {
	var ws []string
	for _, l := range strings.Split(out, "\n") {
		if w, ok := strings.CutPrefix(l, "warning: "); ok {
			ws = append(ws, w)
		}
	}
	return strings.Join(ws, "; ")
}

func findJob(id string) *queue.Job {
	for _, j := range get().jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// postDialog opens over any page while openJob holds an id.
func postDialog(rev *ui.Signal[int]) {
	ui.DialogFor(openJob, func(id string, panel ui.Element) {
		panel.Label("Post").Style(s.Width(620))
		j := findJob(id)
		if j == nil {
			ui.Text("That post is gone from the queue.").Style(body)
			return
		}
		d := get()
		plat, acc := jobPlatform(j), jobAccount(j)
		col := acctPalette[accountColor(d.accts, plat, acc)]
		sending := d.postingOK && d.posting.Job == j.ID
		editable := j.Status != queue.Done && !sending

		ui.Column().Style(s.Gap(14)).Children(func() {
			ui.Row().Style(rowS, s.Gap(12)).Children(func() {
				ui.Box().Style(s.Width(40), s.Height(40), s.Radius(9)).Draw(thumbTile(col, jobVideo(j)))
				ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
					ui.Text(jobText(j)).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(ink), s.SingleLine(true))
					ui.Text(acc + " on " + strings.Join(j.Spec.Targets, ", ") + "   " + j.ID).Style(small)
				})
				stateChip(d, j)
			})
			if sending {
				ui.Text("Going out right now. It can change once the scheduler is done with it.").Style(s.FontSize(12), s.TextColor(brand))
			}
			for t, e := range j.Errors {
				ui.Text(t+": "+e).Style(s.FontSize(12), s.TextColor(bad), s.MaxLines(3))
			}

			// when
			at := ui.NewSignal(j.At.Local().Format("2006-01-02 15:04"))
			when := func() string {
				t, err := folder.ParseWhen(at.Get(), time.Now())
				switch {
				case strings.TrimSpace(at.Get()) == "now":
					return "as soon as the scheduler next looks"
				case err != nil:
					return "try 2027-01-12 09:30, tomorrow 9am or fri 18:00"
				}
				return t.Format("Monday 2 January, 15:04") + ", " + rel(t)
			}
			field("When", func() {
				ui.Row().Style(rowS, s.Gap(8)).Children(func() {
					ui.TextInput(at).Label("Post at").ReadOnly(!editable).Style(s.Width(200))
					ui.Text(when).Style(small)
				})
			})

			// what
			var save []func(*queue.Job)
			sent := func(t string) bool { _, ok := j.Results[t]; return ok }
			sp := j.Spec
			if sp.Has("youtube") && sp.YouTube != nil {
				title, desc := ui.NewSignal(sp.YouTube.Title), ui.NewSignal(or(sp.YouTube.Description, sp.Text))
				ro := !editable || sent("youtube")
				field("YouTube title", func() { ui.TextInput(title).Label("YouTube title").ReadOnly(ro) })
				field("YouTube description", func() { ui.TextArea(desc).Lines(3, 8).ReadOnly(ro).Label("YouTube description") })
				if sent("youtube") && editable {
					ui.Text("Already uploaded, so YouTube has the text. Change it from the TUI's YouTube tab.").Style(tiny)
				}
				if !ro {
					save = append(save, func(x *queue.Job) {
						x.Spec.YouTube.Title, x.Spec.YouTube.Description = title.Peek(), desc.Peek()
					})
				}
			}
			if sp.Has("instagram") && sp.Instagram != nil {
				cap := ui.NewSignal(or(sp.Instagram.Caption, sp.Text))
				ro := !editable || sent("instagram")
				field("Instagram caption", func() { ui.TextArea(cap).Lines(3, 10).ReadOnly(ro).Label("Instagram caption") })
				if !ro {
					save = append(save, func(x *queue.Job) { x.Spec.Instagram.Caption = cap.Peek() })
				}
			}
			if sp.Has("linkedin") && sp.LinkedIn != nil {
				txt := ui.NewSignal(or(sp.LinkedIn.Text, sp.Text))
				ro := !editable || sent("linkedin")
				field("LinkedIn text", func() { ui.TextArea(txt).Lines(3, 10).ReadOnly(ro).Label("LinkedIn text") })
				if !ro {
					save = append(save, func(x *queue.Job) { x.Spec.LinkedIn.Text = txt.Peek() })
				}
			}

			// who, for single-platform posts that haven't gone anywhere yet
			who := ui.NewSignal(acc)
			var names []string
			for _, a := range d.accts {
				if a.Platform == plat {
					names = append(names, a.Name)
				}
			}
			if editable && len(j.Spec.Targets) == 1 && len(j.Results) == 0 && len(names) > 1 {
				if !slices.Contains(names, acc) {
					names = append(names, acc)
				}
				field("Account", func() { ui.Select(who, names).Label("Account").Style(s.Width(240)) })
				save = append(save, func(x *queue.Job) {
					a := who.Peek()
					switch {
					case x.Spec.YouTube != nil:
						x.Spec.YouTube.Account = a
					case x.Spec.Instagram != nil:
						x.Spec.Instagram.Account = a
					case x.Spec.LinkedIn != nil:
						x.Spec.LinkedIn.Account = a
					}
				})
			}

			for _, r := range j.Results {
				if r.URL != "" {
					u := r.URL
					ui.Row().Style(rowS).Children(func() {
						ui.Text(u).Style(s.FontSize(12), s.TextColor(brand), s.SingleLine(true), s.Cursor(s.CursorPointer)).OnClick(func() { openURL(u) })
					})
				}
			}

			ui.Row().Style(rowS, s.Gap(8), s.Padding(6, 0, 0, 0)).Children(func() {
				label := status.JobLabel(j)
				if editable {
					confirm := ui.NewSignal(false)
					ui.Dynamic(func() {
						if confirm.Get() {
							btn("Remove it", true, func() {
								openJob.Set("")
								edit(rev, "removed "+label, func(st *queue.Store) error { return st.Remove(id) })
							})
							btn("Keep", false, func() { confirm.Set(false) })
							return
						}
						btn("Remove", false, func() { confirm.Set(true) })
					})
				}
				btn("Duplicate as draft", false, func() {
					openJob.Set("")
					edit(rev, "copied to drafts: "+label, func(st *queue.Store) error {
						sp := j.Spec
						nj := queue.NewJob(&sp)
						nj.ToDraft()
						nj.At = j.At
						return st.Add(nj)
					})
				})
				ui.Spacer()
				if !editable {
					btn("Close", true, func() { openJob.Set("") })
					return
				}
				if j.Status == queue.Draft {
					btn("Save as draft", false, func() {
						saveText(rev, id, save, "")
					})
					btn("Schedule", true, func() {
						saveText(rev, id, save, at.Peek())
					})
					return
				}
				btn("Move to drafts", false, func() {
					saveText(rev, id, save, "")
					postr(rev, "moved to drafts: "+label, "queue", "draft", id)
				})
				btn("Save", true, func() {
					t := at.Peek()
					if t == j.At.Local().Format("2006-01-02 15:04") && j.Status == queue.Pending {
						t = "" // time untouched: no need to bother YouTube
					}
					saveText(rev, id, save, t)
				})
			})
		})
	})
}

// saveText writes the text and account edits, then hands a time change to the CLI.
func saveText(rev *ui.Signal[int], id string, save []func(*queue.Job), at string) {
	openJob.Set("")
	if len(save) > 0 {
		edit(rev, "saved", func(st *queue.Store) error {
			return st.Edit(id, func(x *queue.Job) error {
				for _, f := range save {
					f(x)
				}
				x.Updated = time.Now()
				return nil
			})
		})
	}
	if at != "" {
		postr(rev, "scheduled for "+at, "queue", "schedule", id, at)
	}
}

func field(name string, fn func()) {
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(name).Style(label)
		fn()
	})
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func stateChip(d snap, j *queue.Job) {
	plat, acc := jobPlatform(j), jobAccount(j)
	switch {
	case d.postingOK && d.posting.Job == j.ID:
		chip("posting now", brand, brand.Alpha(0.12))
	case j.Status == queue.Done:
		chip("posted", good, goodBg)
	case j.Status == queue.Draft:
		chip("draft", sub, panel2)
	case j.Status == queue.Failed && j.Duplicate:
		chip("held", warn, warnBg)
	case j.Status == queue.Failed:
		chip("failed", bad, badBg)
	default:
		if _, ok := d.paused[plat+":"+acc]; ok {
			chip("paused", warn, warnBg)
		} else if j.Attempts > 0 {
			chip("retrying", warn, warnBg)
		} else {
			chip("waiting", brand, brand.Alpha(0.12))
		}
	}
}

func plainPlural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
