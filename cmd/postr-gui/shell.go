package main

import (
	"context"
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/accounts"
)

var pages = []struct {
	id, name string
	icon     *ui.SVG
}{
	{"home", "Home", icHome},
	{"queue", "Queue", icQueue},
	{"calendar", "Calendar", icCal},
	{"accounts", "Accounts", icUser},
	{"settings", "Settings", icGear},
}

// app is the whole window. rev bumps whenever the snapshot changes; page
// bodies are rebuilt then, which is cheap at postr's sizes.
// curPage lets a chart click switch pages.
var curPage *ui.Signal[string]

func goPage(id string) {
	if curPage != nil {
		curPage.Set(id)
	}
}

func app(page *ui.Signal[string], rev *ui.Signal[int], live bool) func() {
	curPage, curRev = page, rev
	return func() {
		uiCtx = ui.Current()
		shortcuts(page, rev)
		if live {
			startLoops(uiCtx, rev)
		}
		// files dropped anywhere on the window start a draft
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Position(s.Relative)).
			OnFileDragOver(dropOver.Set).OnFileDrop(onDrop).Children(func() {
			// the layout setting can change while the window is open
			ui.DynamicOn(func() string { rev.Get(); return currentLayout() }, func(l string) {
				switch l {
				case "top":
					topLayout(page, rev, live)
				case "rail":
					railLayout(page, rev, live)
				case "side":
					sideLayout(page, rev, live)
				default:
					ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(bg)).Children(func() {
						sidebar(page, rev, live)
						ui.ScrollView().Style(s.Grow(1), s.Basis(0)).Children(func() {
							ui.Column().Style(s.Padding(22, 26, 26, 26), s.Gap(16)).Children(func() {
								header(page, rev)
								pageBody(page, rev)
							})
						})
					})
				}
			})
			ui.Show(dropOver.Get, func() {
				ui.Column().Style(s.Position(s.Absolute), s.Insets(12), s.Radius(16), s.BorderWidth(2), s.BorderColor(brand),
					s.Background(brand.Alpha(0.10)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text("Drop to start a draft").Style(s.FontSize(18), s.FontWeight(s.Semibold), s.TextColor(brand))
				})
			})
		})
		postDialog(rev)
		newDraftDialog(rev)
	}
}

// pageBody is the current page.
func pageBody(page *ui.Signal[string], rev *ui.Signal[int]) {
	ui.DynamicOn(func() string { return fmt.Sprint(page.Get(), rev.Get()) }, func(string) {
		if msg := get().cliOld; msg != "" {
			ui.Row().Style(rowS, s.Gap(10), s.Padding(10, 14), s.Radius(10), s.Background(warnBg), s.BorderWidth(1), s.BorderColor(warn.Alpha(0.4))).Children(func() {
				dot(warn, 8)
				ui.Text(msg).Style(s.FontSize(12.5), s.TextColor(ink), s.Grow(1), s.Basis(0))
			})
		}
		switch page.Peek() {
		case "home":
			homePage(page)
		case "queue":
			queuePage(rev)
		case "calendar":
			// month, week and view changes redraw just the calendar
			ui.DynamicOn(func() string { return calMonth.Get() + calWeek.Get() + fmt.Sprint(calView.Get()) }, func(string) {
				calendarPage(rev)
			})
		case "accounts":
			accountsPage(rev)
		case "settings":
			settingsPage(rev)
		}
	})
}

var curRev *ui.Signal[int]

var (
	calMonth = ui.NewSignal(time.Now().Format("2006-01"))
	calView  = ui.NewSignal(0) // 0 month, 1 week
	calWeek  = ui.NewSignal(monday(time.Now()).Format("2006-01-02"))
)

func monday(t time.Time) time.Time {
	t = t.Local()
	return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, time.Local)
}

func sidebar(page *ui.Signal[string], rev *ui.Signal[int], live bool) {
	top := float32(18)
	if live {
		top = 40 // room for the window buttons in the hidden title bar
	}
	ui.Column().Style(s.Width(224), s.Padding(top, 14, 18, 14), s.Gap(4), s.BorderWidth(0, 1, 0, 0), s.BorderColor(line)).DragWindow().Children(func() {
		ui.Row().Style(rowS, s.Gap(10), s.Padding(0, 6, 18, 6)).Children(func() {
			ui.Box().Style(s.Width(30), s.Height(30)).Draw(logo)
			ui.Text("postr").Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(ink), s.LetterSpacing(-0.3))
		})
		for _, p := range pages {
			navItem(page, p.id, p.name, p.icon, rev)
		}
		ui.Text("ACCOUNTS").Style(s.FontSize(10), s.FontWeight(s.Semibold), s.TextColor(faint), s.LetterSpacing(0.8), s.Padding(20, 10, 6, 10))
		ui.DynamicOn(rev.Get, func(int) {
			d := get()
			for i, a := range d.accts {
				ui.Row().Style(rowS, s.Padding(5, 10), s.Gap(9)).Children(func() {
					dot(acctPalette[i%len(acctPalette)], 7)
					ui.Text(a.Name).Style(s.FontSize(12.5), s.TextColor(sub), s.SingleLine(true), s.Grow(1), s.Basis(0))
					if a.State == accounts.Expired {
						dot(bad, 6)
					} else if _, ok := d.paused[a.Key()]; ok {
						ui.Text("paused").Style(tiny)
					}
				})
			}
		})
		ui.Spacer()
		ui.DynamicOn(rev.Get, func(int) { schedCard(get()) })
	})
}

func navItem(page *ui.Signal[string], id, name string, ic *ui.SVG, rev *ui.Signal[int]) {
	ui.Row().Style(s.Dynamic(func() s.Attr {
		st := s.Of(rowS, s.Padding(8, 10), s.Radius(9), s.Gap(10), s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2)))
		if page.Get() == id {
			st = s.Of(st, s.Background(panel2))
		}
		return st
	})).Label(name).Focusable().OnClick(func() { page.Set(id) }).Children(func() {
		fg := func() s.Attr {
			if page.Get() == id {
				return s.TextColor(ink)
			}
			return s.TextColor(sub)
		}
		ui.Icon(ic).Style(s.Width(17), s.Height(17), s.Dynamic(fg))
		ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(fg))
		ui.Spacer()
		ui.Text(func() string {
			rev.Get()
			d := get()
			switch id {
			case "queue":
				if n := waiting(d.jobs); n > 0 {
					return fmt.Sprint(n)
				}
			case "accounts":
				return fmt.Sprint(len(d.accts))
			}
			return ""
		}).Style(tiny)
	})
}

func schedCard(d snap) {
	ui.Column().Style(s.Background(panel), s.BorderWidth(1), s.BorderColor(line), s.Radius(12), s.Padding(12), s.Gap(6)).Children(func() {
		col, title := green, "Scheduler running"
		switch {
		case d.postingOK:
			col, title = brand, "Posting now"
		case !d.schedKnown:
			col, title = faint, "Scheduler unknown here"
		case !d.sched:
			col, title = s.Hex("#ef4444"), "Scheduler off"
		}
		ui.Row().Style(rowS).Children(func() {
			dot(col, 8)
			ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(ink))
		})
		var note string
		switch {
		case d.postingOK:
			note = d.posting.What
		case d.schedKnown && !d.sched:
			note = "Nothing goes out. Turn it on: postr daemon install"
		default:
			note = "Nothing posting right now."
			if j := nextJob(d.jobs); j != nil {
				note += " Next: " + jobAccount(j) + " " + rel(j.At)
			}
		}
		ui.Text(note).Style(small, s.LineHeight(1.4))
		v := "postr-gui " + version
		if d.daemonOK && d.sched {
			v = "scheduler " + d.daemon.Label()
		}
		ui.Text(v).Style(tiny)
	})
}

var pageTitle = map[string]string{"home": "Home", "queue": "Queue", "calendar": "Calendar", "accounts": "Accounts", "settings": "Settings"}

func header(page *ui.Signal[string], rev *ui.Signal[int]) {
	ui.Row().Style(rowS, s.Gap(12)).DragWindow().Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(time.Now().Format("Monday, 2 January")).Style(small)
			ui.Text(func() string { return pageTitle[page.Get()] }).Style(s.FontSize(24), s.FontWeight(s.Bold), s.TextColor(ink), s.LetterSpacing(-0.6))
		})
		ui.Spacer()
		ui.Text(func() string {
			rev.Get()
			d := get()
			switch {
			case d.netLoading:
				return "Refreshing..."
			case !d.netAt.IsZero():
				return "Numbers from " + d.netAt.Format("15:04")
			}
			return ""
		}).Style(small)
		ui.Row().Style(rowS, s.Gap(6), s.Padding(7, 12), s.Radius(9), s.BorderWidth(1), s.BorderColor(line), s.Background(panel),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2))).Label("Refresh numbers").Focusable().OnClick(func() { refreshNet(rev, true) }).Children(func() {
			ui.Icon(icRefresh).Style(s.Width(15), s.Height(15), s.TextColor(sub))
			ui.Text("Refresh").Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(ink))
		})
	})
}

var (
	uiCtx   *ui.Context
	loadCtx = context.Background()
)

// startLoops runs the 2s file watch and the 15 minute number refresh.
func startLoops(c *ui.Context, rev *ui.Signal[int]) {
	uiCtx = c
	bump := func() { c.Post(func() { rev.Set(rev.Peek() + 1) }) }
	go func() {
		update(func(s *snap) { loadLocal(s); loadSched(s); loadSettings(s); loadCaps(s) })
		bump()
		refreshNet(rev, false)
		last, n := fingerprint(), 0
		for range time.Tick(2 * time.Second) {
			n++
			fp := fingerprint()
			if n%5 == 0 { // launchctl isn't free
				was := get().sched
				update(loadSched)
				if get().sched != was {
					bump()
				}
			}
			if fp != last {
				last = fp
				update(func(s *snap) { loadLocal(s); loadSettings(s) })
				bump()
			}
			if n%450 == 0 {
				refreshNet(rev, false)
			}
		}
	}()
}

func refreshNet(rev *ui.Signal[int], force bool) {
	if get().netLoading {
		return
	}
	update(func(s *snap) { s.netLoading = true })
	bump := func() {
		if uiCtx != nil {
			uiCtx.Post(func() { rev.Set(rev.Peek() + 1) })
		}
	}
	bump()
	go func() {
		ctx, cancel := context.WithTimeout(loadCtx, 90*time.Second)
		defer cancel()
		yt, ig, st, errs := loadNet(ctx, get().accts, force)
		update(func(s *snap) {
			s.yt, s.ig, s.stats, s.netErr, s.netLoading, s.netAt = yt, ig, st, errs, false, time.Now()
		})
		bump()
	}()
}
