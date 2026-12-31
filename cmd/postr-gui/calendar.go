package main

import (
	"sort"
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
}

func calendarPage() {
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
			items[dayKey(j.At)] = append(items[dayKey(j.At)], calItem{j.At, acc, acctPalette[accountColor(d.accts, plat, acc)], false})
		}
	}
	for _, e := range d.hist {
		items[dayKey(e.At)] = append(items[dayKey(e.At)], calItem{e.At, e.Account, acctPalette[accountColor(d.accts, e.Platform, e.Account)], true})
	}
	for k := range items {
		sort.Slice(items[k], func(a, b int) bool { return items[k][a].at.Before(items[k][b].at) })
	}
	card(0, func() {
		ui.Row().Style(rowS, s.Gap(10)).Children(func() {
			ui.Text(first.Format("January 2006")).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(ink))
			ui.Spacer()
			nav := func(ic *ui.SVG, name string, months int) {
				ui.Box().Style(s.Padding(6), s.Radius(8), s.BorderWidth(1), s.BorderColor(line), s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2))).
					Label(name).Focusable().OnClick(func() { calMonth.Set(first.AddDate(0, months, 0).Format("2006-01")) }).
					Children(func() { ui.Icon(ic).Style(s.Width(15), s.Height(15), s.TextColor(sub)) })
			}
			nav(icLeft, "Previous month", -1)
			btn("Today", false, func() { calMonth.Set(time.Now().Format("2006-01")) })
			nav(icRight, "Next month", 1)
		})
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
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(96), s.Padding(8), s.Gap(4), s.Radius(10), s.Background(cellBg), s.BorderWidth(1), s.BorderColor(border)).Children(func() {
						numCol := ink
						if !in {
							numCol = faint
						}
						ui.Text(day.Format("2")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(numCol))
						list := items[dayKey(day)]
						for k, it := range list {
							if k == 3 {
								ui.Text("+" + itoa(len(list)-3) + " more").Style(tiny)
								break
							}
							ui.Row().Style(rowS, s.Gap(5)).Children(func() {
								if it.posted {
									dot(it.col, 6)
								} else {
									ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.BorderWidth(1.5), s.BorderColor(it.col))
								}
								ui.Text(it.at.Local().Format("15:04")+" "+it.account).Style(s.FontSize(11), s.TextColor(sub), s.SingleLine(true))
							})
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
		})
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
