package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/queue"
)

type calItem struct {
	at      time.Time
	account string
	col     s.Color
	posted  bool
	id      string // queued posts only
	text    string
	url     string // posted ones
}

func firstLine(t string) string {
	f, _, _ := strings.Cut(strings.TrimSpace(t), "\n")
	return f
}

var calDay = ui.NewSignal("") // the day picked for the panel under the month

// moveTo reschedules a post to day, keeping its time of day.
func moveTo(rev *ui.Signal[int], id string, day time.Time) { moveToHour(rev, id, day, -1) }

// moveToHour is moveTo onto an hour too (-1 keeps the post's hour). The
// minutes always stay.
func moveToHour(rev *ui.Signal[int], id string, day time.Time, hour int) {
	j := findJob(id)
	if j == nil {
		return
	}
	t := j.At.Local()
	h := t.Hour()
	if hour >= 0 {
		h = hour
	}
	at := time.Date(day.Year(), day.Month(), day.Day(), h, t.Minute(), 0, 0, time.Local)
	if at.Before(time.Now()) {
		flash.Set("that time has passed; pick a later day")
		return
	}
	verb := "moved"
	if j.Status == queue.Draft {
		verb = "scheduled"
	}
	postr(rev, verb+" to "+at.Format("Mon 2 Jan 15:04")+": "+jobText(j), "queue", "schedule", id, at.Format("2006-01-02 15:04"))
}

func calendarPage(rev *ui.Signal[int]) {
	d := get()
	month, err := time.ParseInLocation("2006-01", calMonth.Peek(), time.Local)
	if err != nil {
		month = time.Now()
	}
	first := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.Local)
	items := map[string][]calItem{}
	for _, j := range d.jobs {
		if j.Status == queue.Pending {
			plat, acc := jobPlatform(j), jobAccount(j)
			items[dayKey(j.At)] = append(items[dayKey(j.At)], calItem{j.At, acc, acctPalette[accountColor(d.accts, plat, acc)], false, j.ID, jobText(j), ""})
		}
	}
	for _, e := range d.hist {
		items[dayKey(e.At)] = append(items[dayKey(e.At)], calItem{e.At, e.Account, acctPalette[accountColor(d.accts, e.Platform, e.Account)], true, "", firstLine(e.Text), e.URL})
	}
	for k := range items {
		sort.Slice(items[k], func(a, b int) bool { return items[k][a].at.Before(items[k][b].at) })
	}
	var drafts []*queue.Job
	for _, j := range d.jobs {
		if j.Status == queue.Draft {
			drafts = append(drafts, j)
		}
	}
	ui.Row().Style(s.Gap(16), s.Align(s.Start)).Children(func() {
		card(1, func() {
			week := calView.Peek() == 1
			wk, _ := time.ParseInLocation("2006-01-02", calWeek.Peek(), time.Local)
			ui.Row().Style(rowS, s.Gap(10)).Children(func() {
				title := first.Format("January 2006")
				if week {
					title = "Week of " + wk.Format("2 January 2006")
				}
				ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(ink))
				ui.Segmented(calView, "Month", "Week").Style(s.Width(s.MaxContent))
				ui.Spacer()
				nav := func(ic *ui.SVG, name string, step int) {
					ui.Box().Style(s.Padding(6), s.Radius(8), s.BorderWidth(1), s.BorderColor(line), s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2))).
						Label(name).Focusable().OnClick(func() {
						if week {
							calWeek.Set(wk.AddDate(0, 0, 7*step).Format("2006-01-02"))
						} else {
							calMonth.Set(first.AddDate(0, step, 0).Format("2006-01"))
						}
					}).
						Children(func() { ui.Icon(ic).Style(s.Width(15), s.Height(15), s.TextColor(sub)) })
				}
				flashLine(curRev)
				nav(icLeft, "Previous", -1)
				btn("Today", false, func() {
					calMonth.Set(time.Now().Format("2006-01"))
					calWeek.Set(monday(time.Now()).Format("2006-01-02"))
				})
				nav(icRight, "Next", 1)
			})
			if week {
				weekGrid(wk, items, rev)
				return
			}
			ui.Row().Style(s.Gap(8)).Children(func() {
				for _, n := range []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"} {
					ui.Text(n).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(faint), s.Grow(1), s.Basis(0), s.Padding(4, 8))
				}
			})
			start := first.AddDate(0, 0, -((int(first.Weekday()) + 6) % 7))
			today := dayKey(time.Now())
			for w := 0; w < 6; w++ {
				if w > 0 && start.AddDate(0, 0, w*7).Month() != first.Month() {
					break
				}
				ui.Row().Style(s.Gap(8), s.Align(s.Stretch)).Children(func() {
					for i := 0; i < 7; i++ {
						day := start.AddDate(0, 0, w*7+i)
						in := day.Month() == first.Month()
						cellBg, border := panel2, line
						if !in {
							cellBg = bg
						}
						if dayKey(day) == today {
							border = brand
						}
						over := ui.NewSignal(false)
						key := dayKey(day)
						ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(96), s.Padding(8), s.Gap(4), s.Radius(10), s.BorderWidth(1), s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								switch {
								case over.Get():
									return s.Of(s.Background(brand.Alpha(0.16)), s.BorderColor(brand), s.BorderWidth(2))
								case calDay.Get() == key:
									return s.Of(s.Background(cellBg), s.BorderColor(brand.Alpha(0.6)))
								}
								return s.Of(s.Background(cellBg), s.BorderColor(border))
							})).
							Label("day " + key).
							OnClick(func() {
								if calDay.Peek() == key {
									calDay.Set("")
								} else {
									calDay.Set(key)
								}
							}).
							OnDragOver(func(_ dragJob, in bool) { over.Set(in) }).
							OnDrop(func(dj dragJob, _ ui.Point) { over.Set(false); moveTo(rev, dj.id, day) }).
							Children(func() {
								numCol := ink
								if !in {
									numCol = faint
								}
								ui.Text(day.Format("2")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(numCol))
								list := items[key]
								for k, it := range list {
									if k == 3 {
										ui.Text("+" + itoa(len(list)-3) + " more").Style(tiny)
										break
									}
									calPill(it)
								}
							})
					}
				})
			}
			ui.Row().Style(rowS, s.Gap(14)).Children(func() {
				dot(sub, 6)
				ui.Text("posted").Style(tiny)
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.BorderWidth(1.5), s.BorderColor(sub))
				ui.Text("queued").Style(tiny)
				ui.Spacer()
				ui.Text("Drag a queued post or a draft onto a day to move it. Click a day for the full list.").Style(tiny)
			})
		})
		draftTray(drafts)
	})
	ui.Dynamic(func() {
		key := calDay.Get()
		if key == "" {
			return
		}
		day, _ := time.ParseInLocation("2006-01-02", key, time.Local)
		list := items[key]
		card(0, func() {
			cardHead(day.Format("Monday 2 January"), plural(len(list), "post", "posts"))
			if len(list) == 0 {
				empty("Nothing that day. Drag a post or a draft here.")
			}
			for _, it := range list {
				ui.Row().Style(rowS, s.Gap(10), s.Padding(6, 8), s.Radius(8), s.Hover(s.Background(panel2)), s.Cursor(s.CursorPointer)).
					OnClick(func() {
						switch {
						case it.id != "":
							openJob.Set(it.id)
						case it.url != "":
							openURL(it.url)
						}
					}).Children(func() {
					ui.Text(it.at.Local().Format("15:04")).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(ink), s.Width(44))
					dot(it.col, 7)
					ui.Text(it.account).Style(small, s.Width(130), s.SingleLine(true))
					ui.Text(it.text).Style(body, s.Grow(1), s.Basis(0), s.SingleLine(true))
					if it.posted {
						chip("posted", good, goodBg)
					} else {
						chip("waiting", brand, brand.Alpha(0.12))
					}
				})
			}
		})
	})
}

// calPill is one post in a day cell; queued ones open on click and drag to another day.
func calPill(it calItem) {
	row := ui.Row().Style(rowS, s.Gap(5), s.Radius(5), s.Padding(1, 3), s.Hover(s.Background(panel)))
	if d := get(); it.id != "" && !(d.postingOK && d.posting.Job == it.id) {
		id := it.id
		row.Drag(dragJob{id}).DragStartDistance(6).
			DragLook(s.Opacity(1), s.Background(panel), s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, 0.35)})).
			OnClick(func() { openJob.Set(id) }).Tooltip(it.text).Label("post " + id)
	}
	row.Children(func() {
		if it.posted {
			dot(it.col, 6)
		} else {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.BorderWidth(1.5), s.BorderColor(it.col))
		}
		ui.Text(it.at.Local().Format("15:04")+" "+it.account).Style(s.FontSize(11), s.TextColor(sub), s.SingleLine(true))
	})
}

// draftTray lists drafts beside the month, to drag onto a day.
func draftTray(drafts []*queue.Job) {
	d := get()
	ui.Column().Style(cardS, s.Width(250), s.Gap(8)).Children(func() {
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Drafts").Style(h2)
			ui.Spacer()
			btn("New", false, func() { startDraft("") })
		})
		if len(drafts) == 0 {
			ui.Text("No drafts. Move a post to drafts from the queue, or postr post FILE --draft.").Style(small)
			return
		}
		ui.Text("Drag one onto a day to schedule it, at the time it has.").Style(tiny)
		for _, j := range drafts {
			plat, acc := jobPlatform(j), jobAccount(j)
			col := acctPalette[accountColor(d.accts, plat, acc)]
			id := j.ID
			ui.Column().Style(s.Gap(3), s.Padding(8, 10), s.Radius(9), s.BorderWidth(1), s.BorderColor(line), s.Background(panel2), s.Cursor(s.CursorPointer)).
				Drag(dragJob{id}).DragStartDistance(6).
				DragLook(s.Opacity(1), s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, 0.35)})).
				OnClick(func() { openJob.Set(id) }).Label("draft " + id).Children(func() {
				ui.Text(jobText(j)).Style(body, s.MaxLines(2))
				ui.Row().Style(rowS, s.Gap(6)).Children(func() {
					dot(col, 6)
					ui.Text(acc).Style(small)
					ui.Spacer()
					ui.Text(j.At.Local().Format("15:04")).Style(tiny)
				})
			})
		}
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// weekGrid is a week by hour. Dropping a post on a slot moves it to that
// day and hour, keeping its minutes.
func weekGrid(wk time.Time, items map[string][]calItem, rev *ui.Signal[int]) {
	lo, hi := 8, 20
	for i := 0; i < 7; i++ {
		for _, it := range items[dayKey(wk.AddDate(0, 0, i))] {
			lo, hi = min(lo, it.at.Local().Hour()), max(hi, it.at.Local().Hour())
		}
	}
	today := dayKey(time.Now())
	ui.Row().Style(s.Gap(6)).Children(func() {
		ui.Box().Style(s.Width(44))
		for i := 0; i < 7; i++ {
			day := wk.AddDate(0, 0, i)
			col := faint
			if dayKey(day) == today {
				col = brand
			}
			ui.Text(day.Format("Mon 2")).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(col), s.Grow(1), s.Basis(0), s.Padding(4, 8))
		}
	})
	for h := lo; h <= hi; h++ {
		ui.Row().Style(s.Gap(6), s.Align(s.Stretch)).Children(func() {
			ui.Text(fmt.Sprintf("%02d:00", h)).Style(tiny, s.Width(44), s.Padding(6, 0))
			for i := 0; i < 7; i++ {
				day := wk.AddDate(0, 0, i)
				var here []calItem
				for _, it := range items[dayKey(day)] {
					if it.at.Local().Hour() == h {
						here = append(here, it)
					}
				}
				over := ui.NewSignal(false)
				slot := time.Date(day.Year(), day.Month(), day.Day(), h, 59, 0, 0, time.Local)
				past := slot.Before(time.Now())
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(30), s.Padding(3), s.Gap(2), s.Radius(6), s.BorderWidth(1),
					s.Dynamic(func() s.Attr {
						switch {
						case over.Get():
							return s.Of(s.Background(brand.Alpha(0.16)), s.BorderColor(brand))
						case past:
							return s.Of(s.Background(bg), s.BorderColor(line.Alpha(0.5)))
						}
						return s.Of(s.Background(panel2), s.BorderColor(line))
					})).
					Label(fmt.Sprintf("slot %s %02d", dayKey(day), h)).
					OnDragOver(func(_ dragJob, in bool) { over.Set(in) }).
					OnDrop(func(dj dragJob, _ ui.Point) { over.Set(false); moveToHour(rev, dj.id, day, h) }).
					Children(func() {
						for _, it := range here {
							calPill(it)
						}
					})
			}
		})
	}
	ui.Text("Drag a post or a draft onto a slot to move it to that day and hour; it keeps its minutes.").Style(tiny)
}
