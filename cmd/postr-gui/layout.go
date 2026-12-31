package main

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nkapila6/postr/internal/accounts"
)

// layoutFlag is -layout, which beats the layout setting for one run.
var layoutFlag string

// currentLayout is the window's frame: "sidebar", "top" (a bar across the
// top), "rail" (a slim icon strip) or "side" (a soft sidebar).
func currentLayout() string {
	if layoutFlag != "" {
		return layoutFlag
	}
	for _, st := range get().settings {
		if st.Key == "layout" {
			return st.Value
		}
	}
	return "sidebar"
}

func navCount(id string) string {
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
}

// schedState is the scheduler in a colour, a few words and a longer note.
func schedState(d snap) (s.Color, string, string) {
	switch {
	case d.postingOK:
		return brand, "Posting now", d.posting.What
	case !d.schedKnown:
		return faint, "Scheduler unknown", "Can't tell if the scheduler runs here"
	case !d.sched:
		return s.Hex("#ef4444"), "Scheduler off", "Nothing goes out. Turn it on: postr daemon install"
	}
	note := "Nothing posting right now"
	if j := nextJob(d.jobs); j != nil {
		note = "Next: " + jobAccount(j) + " " + rel(j.At)
	}
	return green, "Running", note
}

// pulse is a status dot with a soft ring, the "live" look.
func pulse(col s.Color, size float32) {
	ui.Box().Style(s.Width(size+8), s.Height(size+8)).Draw(func(p *ui.Painter, r ui.Rect) {
		var ring, d ui.Path
		ring.Circle(r.X+r.W/2, r.Y+r.H/2, r.W/2)
		p.FillPath(&ring, col.Alpha(0.18))
		d.Circle(r.X+r.W/2, r.Y+r.H/2, size/2)
		p.FillPath(&d, col)
	})
}

// avatar is an account's initial on its colour, with the platform under it.
func avatar(name string, col s.Color, size float32) {
	ini := strings.ToUpper(string([]rune(name)[:1]))
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size*0.32), s.Background(col.Alpha(0.18)),
		s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(ini).Style(s.FontSize(size*0.45), s.FontWeight(s.Bold), s.TextColor(col))
	})
}

func refreshBtn(rev *ui.Signal[int], withText bool) {
	ui.Row().Style(rowS, s.Gap(6), s.Padding(7, 10), s.Radius(9), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(panel2))).Label("Refresh numbers").Focusable().
		Tooltip(func() string {
			rev.Get()
			if d := get(); !d.netAt.IsZero() {
				return "Numbers from " + d.netAt.Format("15:04")
			}
			return "Refresh numbers"
		}).
		OnClick(func() { refreshNet(rev, true) }).Children(func() {
		ui.Icon(icRefresh).Style(s.Width(15), s.Height(15), s.TextColor(sub))
		if withText {
			ui.Text(func() string {
				rev.Get()
				if get().netLoading {
					return "Refreshing"
				}
				return "Refresh"
			}).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(sub))
		}
	})
}

// pageHead is the date and title over a page's content.
func pageHead(page *ui.Signal[string], right func()) {
	ui.Row().Style(rowS, s.Gap(12), s.Align(s.End)).Children(func() {
		ui.Column().Style(s.Gap(3)).Children(func() {
			ui.Text(time.Now().Format("Monday, 2 January")).Style(s.FontSize(12), s.TextColor(faint), s.FontWeight(s.Medium))
			ui.Text(func() string { return pageTitle[page.Get()] }).Style(s.FontSize(26), s.FontWeight(s.Bold), s.TextColor(ink), s.LetterSpacing(-0.8))
		})
		ui.Spacer()
		if right != nil {
			right()
		}
	})
}

// --- A: top bar ---

func topLayout(page *ui.Signal[string], rev *ui.Signal[int], live bool) {
	left := float32(20)
	if live {
		left = 86 // the window buttons
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg)).Children(func() {
		ui.Row().Style(rowS, s.Height(58), s.Padding(0, 20, 0, left), s.Gap(16), s.BorderWidth(0, 0, 1, 0), s.BorderColor(line),
			s.Background(panel)).DragWindow().Children(func() {
			ui.Row().Style(rowS, s.Gap(9), s.Basis(0), s.Grow(1)).Children(func() {
				ui.Box().Style(s.Width(26), s.Height(26)).Draw(logo)
				ui.Text("postr").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(ink), s.LetterSpacing(-0.4))
			})
			// pill tabs in the middle
			ui.Row().Style(rowS, s.Gap(2), s.Padding(3), s.Radius(11), s.Background(panel2)).Children(func() {
				for _, p := range pages {
					topTab(page, p.id, p.name, p.icon, rev)
				}
			})
			ui.Row().Style(rowS, s.Gap(8), s.Basis(0), s.Grow(1), s.Justify(s.End)).Children(func() {
				ui.DynamicOn(rev.Get, func(int) {
					col, title, note := schedState(get())
					ui.Row().Style(rowS, s.Gap(4), s.Padding(4, 12, 4, 6), s.Radius(999), s.BorderWidth(1), s.BorderColor(line)).
						Tooltip(note).Children(func() {
						pulse(col, 7)
						ui.Text(title).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink))
						ui.Text("· "+strings.TrimPrefix(note, "Next: ")).Style(s.FontSize(12), s.TextColor(sub), s.SingleLine(true), s.MaxWidth(220))
					})
				})
				refreshBtn(rev, false)
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.Basis(0)).Children(func() {
			ui.Column().Style(s.Padding(26, 32, 32, 32), s.Gap(18), s.Width(s.Fill), s.MaxWidth(1480), s.AlignSelf(s.Center)).Children(func() {
				pageHead(page, func() { accountChips(rev) })
				pageBody(page, rev)
			})
		})
	})
}

func topTab(page *ui.Signal[string], id, name string, ic *ui.SVG, rev *ui.Signal[int]) {
	on := func() bool { return page.Get() == id }
	ui.Row().Style(s.Dynamic(func() s.Attr {
		st := s.Of(rowS, s.Gap(7), s.Padding(6, 13), s.Radius(8), s.Cursor(s.CursorPointer))
		if on() {
			return s.Of(st, s.Background(panel), s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.Hex("#000000").Alpha(0.12)}))
		}
		return s.Of(st, s.Hover(s.Background(panel.Alpha(0.5))))
	})).Label(name).Focusable().OnClick(func() { page.Set(id) }).Children(func() {
		fg := func() s.Attr {
			if on() {
				return s.TextColor(ink)
			}
			return s.TextColor(sub)
		}
		ui.Icon(ic).Style(s.Width(15), s.Height(15), s.Dynamic(fg))
		ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(fg))
		ui.Text(func() string { rev.Get(); return navCount(id) }).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(faint))
	})
}

// accountChips are the accounts as small avatars, warnings on the ones that need you.
func accountChips(rev *ui.Signal[int]) {
	ui.DynamicOn(rev.Get, func(int) {
		d := get()
		ui.Row().Style(rowS, s.Gap(6)).Children(func() {
			for i, a := range d.accts {
				col := acctPalette[i%len(acctPalette)]
				tip := a.Name + " · " + platformShort(a.Platform)
				_, paused := d.paused[a.Key()]
				switch {
				case a.State == accounts.Expired:
					tip += " · login expired"
				case paused:
					tip += " · paused"
				}
				ui.Box().Style(s.Position(s.Relative), s.Cursor(s.CursorPointer)).Tooltip(tip).
					OnClick(func() { goPage("accounts") }).Children(func() {
					avatar(a.Name, col, 28)
					if a.State == accounts.Expired || paused {
						c := warn
						if a.State == accounts.Expired {
							c = bad
						}
						ui.Box().Style(s.Position(s.Absolute), s.Top(-2), s.Left(21), s.Width(9), s.Height(9), s.Radius(5),
							s.Background(c), s.BorderWidth(2), s.BorderColor(bg))
					}
				})
			}
		})
	})
}

// --- B: icon rail ---

func railLayout(page *ui.Signal[string], rev *ui.Signal[int], live bool) {
	top := float32(16)
	if live {
		top = 44
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(bg)).Children(func() {
		ui.Column().Style(s.Width(72), s.Padding(top, 0, 16, 0), s.Gap(6), s.Align(s.Center), s.Background(panel),
			s.BorderWidth(0, 1, 0, 0), s.BorderColor(line)).DragWindow().Children(func() {
			ui.Box().Style(s.Width(34), s.Height(34), s.Margin(0, 0, 14, 0)).Draw(logo)
			for _, p := range pages {
				railItem(page, p.id, p.name, p.icon, rev)
			}
			ui.Spacer()
			ui.DynamicOn(rev.Get, func(int) {
				d := get()
				ui.Column().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 0, 10, 0)).Children(func() {
					for i, a := range d.accts {
						ui.Box().Tooltip(a.Name + " · " + platformShort(a.Platform)).Children(func() {
							avatar(a.Name, acctPalette[i%len(acctPalette)], 30)
						})
					}
				})
				col, title, note := schedState(d)
				ui.Box().Style(s.Padding(6)).Tooltip(title + ". " + note).Children(func() { pulse(col, 9) })
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.Basis(0)).Children(func() {
			ui.Column().Style(s.Padding(24, 30, 30, 30), s.Gap(18)).Children(func() {
				pageHead(page, func() { refreshBtn(rev, true) })
				pageBody(page, rev)
			})
		})
	})
}

func railItem(page *ui.Signal[string], id, name string, ic *ui.SVG, rev *ui.Signal[int]) {
	on := func() bool { return page.Get() == id }
	ui.Column().Style(s.Dynamic(func() s.Attr {
		st := s.Of(s.Width(56), s.Padding(8, 0, 6, 0), s.Gap(3), s.Radius(12), s.Align(s.Center), s.Position(s.Relative), s.Cursor(s.CursorPointer))
		if on() {
			return s.Of(st, s.Background(brand.Alpha(0.14)))
		}
		return s.Of(st, s.Hover(s.Background(panel2)))
	})).Label(name).Focusable().OnClick(func() { page.Set(id) }).Children(func() {
		fg := func() s.Attr {
			if on() {
				return s.TextColor(brand)
			}
			return s.TextColor(sub)
		}
		ui.Icon(ic).Style(s.Width(19), s.Height(19), s.Dynamic(fg))
		ui.Text(name).Style(s.FontSize(10), s.FontWeight(s.Medium), s.Dynamic(fg))
		ui.Show(func() bool { rev.Get(); return navCount(id) != "" && id == "queue" }, func() {
			ui.Text(func() string { rev.Get(); return navCount(id) }).Style(s.Position(s.Absolute), s.Top(3), s.Left(32),
				s.FontSize(9.5), s.FontWeight(s.Bold), s.TextColor(white), s.Background(brand), s.Radius(999), s.Padding(1, 5))
		})
	})
}

// --- C: soft sidebar ---

func sideLayout(page *ui.Signal[string], rev *ui.Signal[int], live bool) {
	top := float32(18)
	if live {
		top = 44
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(sideBg)).Children(func() {
		ui.Column().Style(s.Width(236), s.Padding(top, 12, 14, 12), s.Gap(2)).DragWindow().Children(func() {
			ui.Row().Style(rowS, s.Gap(10), s.Padding(0, 8, 16, 8)).Children(func() {
				ui.Box().Style(s.Width(28), s.Height(28)).Draw(logo)
				ui.Text("postr").Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(ink), s.LetterSpacing(-0.4))
				ui.Spacer()
				refreshBtn(rev, false)
			})
			for _, p := range pages {
				sideItem(page, p.id, p.name, p.icon, rev)
			}
			ui.Text("Accounts").Style(s.FontSize(11.5), s.FontWeight(s.Semibold), s.TextColor(faint), s.Padding(22, 10, 8, 10))
			ui.DynamicOn(rev.Get, func(int) {
				d := get()
				for i, a := range d.accts {
					ui.Row().Style(rowS, s.Padding(5, 8), s.Gap(10), s.Radius(9), s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2))).
						OnClick(func() { goPage("accounts") }).Children(func() {
						avatar(a.Name, acctPalette[i%len(acctPalette)], 24)
						ui.Column().Style(s.Gap(0), s.Grow(1), s.Basis(0)).Children(func() {
							ui.Text(a.Name).Style(s.FontSize(12.5), s.FontWeight(s.Medium), s.TextColor(ink), s.SingleLine(true))
							ui.Text(platformShort(a.Platform)).Style(s.FontSize(10.5), s.TextColor(faint))
						})
						if a.State == accounts.Expired {
							chip("renew", bad, badBg)
						} else if _, ok := d.paused[a.Key()]; ok {
							chip("paused", warn, warnBg)
						}
					})
				}
			})
			ui.Spacer()
			ui.DynamicOn(rev.Get, func(int) {
				col, title, note := schedState(get())
				ui.Row().Style(rowS, s.Gap(8), s.Padding(10), s.Radius(12), s.Background(panel), s.BorderWidth(1), s.BorderColor(line)).Children(func() {
					pulse(col, 8)
					ui.Column().Style(s.Gap(1), s.Grow(1), s.Basis(0)).Children(func() {
						ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(ink))
						ui.Text(note).Style(s.FontSize(11), s.TextColor(sub), s.SingleLine(true))
					})
				})
			})
		})
		// the page sits on a raised sheet, the way the Claude app does it
		ui.Box().Style(s.Grow(1), s.Basis(0), s.Padding(8, 8, 8, 0)).Children(func() {
			ui.ScrollView().Style(s.Grow(1), s.Background(bg), s.Radius(14), s.BorderWidth(1), s.BorderColor(line)).Children(func() {
				ui.Column().Style(s.Padding(24, 28, 28, 28), s.Gap(18)).Children(func() {
					pageHead(page, nil)
					pageBody(page, rev)
				})
			})
		})
	})
}

func sideItem(page *ui.Signal[string], id, name string, ic *ui.SVG, rev *ui.Signal[int]) {
	on := func() bool { return page.Get() == id }
	ui.Row().Style(s.Dynamic(func() s.Attr {
		st := s.Of(rowS, s.Padding(8, 10), s.Radius(9), s.Gap(10), s.Cursor(s.CursorPointer))
		if on() {
			return s.Of(st, s.Background(panel), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.Hex("#000000").Alpha(0.08)}))
		}
		return s.Of(st, s.Hover(s.Background(panel2)))
	})).Label(name).Focusable().OnClick(func() { page.Set(id) }).Children(func() {
		fg := func() s.Attr {
			if on() {
				return s.TextColor(ink)
			}
			return s.TextColor(sub)
		}
		ui.Icon(ic).Style(s.Width(17), s.Height(17), s.Dynamic(func() s.Attr {
			if on() {
				return s.TextColor(brand)
			}
			return s.TextColor(sub)
		}))
		ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Dynamic(fg))
		ui.Spacer()
		ui.Text(func() string { rev.Get(); return navCount(id) }).Style(s.FontSize(11), s.FontWeight(s.Semibold), s.TextColor(faint))
	})
}
