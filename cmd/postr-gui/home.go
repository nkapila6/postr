package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nkapila6/postr/internal/accounts"
	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/queue"
)

const igTime = "2006-01-02T15:04:05-0700"

// daily buckets values into the last n local days, oldest first.
func daily(n int, add func(put func(t time.Time, v float64))) []float64 {
	out := make([]float64, n)
	start := time.Now().Local().AddDate(0, 0, -(n - 1))
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.Local)
	add(func(t time.Time, v float64) {
		i := int(t.Local().Sub(start).Hours() / 24)
		if i >= 0 && i < n {
			out[i] += v
		}
	})
	return out
}

func ytViews(d snap, acc string, n int) []float64 {
	return daily(n, func(put func(time.Time, float64)) {
		for _, x := range d.stats.Days[acc] {
			put(x.Date, float64(x.Views))
		}
	})
}

func igLikes(d snap, acc string, n int) []float64 {
	return daily(n, func(put func(time.Time, float64)) {
		for _, m := range d.ig[acc].Media {
			if t, err := time.Parse(igTime, m.Timestamp); err == nil {
				put(t, float64(m.Likes))
			}
		}
	})
}

type pst struct {
	platform, account, title string
	at                       time.Time
	views                    int64
	url                      string
}

func recentPosts(d snap, days int) []pst {
	cut := time.Now().AddDate(0, 0, -days)
	var out []pst
	for acc, vids := range d.yt {
		for _, v := range vids {
			t, err := time.Parse(time.RFC3339, v.Published)
			if err == nil && !v.Scheduled() && t.After(cut) {
				out = append(out, pst{"youtube", acc, v.Title, t, v.Views, v.URL()})
			}
		}
	}
	for acc, hit := range d.ig {
		for _, m := range hit.Media {
			t, err := time.Parse(igTime, m.Timestamp)
			if err == nil && t.After(cut) {
				out = append(out, pst{"instagram", acc, m.Caption, t, d.stats.Ins[m.ID].Views, m.Permalink})
			}
		}
	}
	return out
}

func homePage(page *ui.Signal[string]) {
	homeLayout(get(), page)
}

func accountsRow(d snap) {
	if len(d.accts) == 0 {
		return
	}
	ui.Row().Style(s.Gap(14), s.Align(s.Stretch), s.Wrap(true)).Children(func() {
		for i, a := range d.accts {
			// LinkedIn has no numbers to show here, like the TUI
			if a.Platform != "linkedin" {
				accountCard(d, a, acctPalette[i%len(acctPalette)])
			}
		}
	})
}

func summaryRow(d snap) {
	ui.Row().Style(s.Gap(14), s.Align(s.Stretch)).Children(func() {
		w := waiting(d.jobs)
		failed := 0
		plats := map[string]bool{}
		for _, j := range d.jobs {
			switch j.Status {
			case queue.Failed:
				failed++
			case queue.Pending:
				plats[jobPlatform(j)] = true
			}
		}
		card(1, func() {
			ui.Text("Queue").Style(label)
			bigWith(fmt.Sprint(w), "waiting")
			switch {
			case failed > 0:
				ui.Text(plural(failed, "post failed", "posts failed")+", see Queue").Style(s.FontSize(12), s.TextColor(bad))
			case nextJob(d.jobs) != nil:
				ui.Text("next " + jobAccount(nextJob(d.jobs)) + " " + rel(nextJob(d.jobs).At)).Style(small)
			default:
				ui.Text("nothing queued").Style(small)
			}
		})
		card(1, func() {
			ui.Text("Accounts").Style(label)
			fine, renew := 0, 0
			for _, a := range d.accts {
				if a.State == accounts.Fine {
					fine++
				} else {
					renew++
				}
			}
			bigWith(fmt.Sprint(fine), "logged in")
			if renew > 0 {
				ui.Text(plural(renew, "login needs renewing", "logins need renewing")).Style(s.FontSize(12), s.TextColor(warn))
			} else {
				ui.Text(fmt.Sprintf("%d YT  %d IG  %d LinkedIn", count(d.accts, "youtube"), count(d.accts, "instagram"), count(d.accts, "linkedin"))).Style(small)
			}
		})
		card(1, func() {
			ui.Text("Posted").Style(label)
			week := 0
			cut := time.Now().AddDate(0, 0, -7)
			for _, e := range d.hist {
				if e.At.After(cut) {
					week++
				}
			}
			bigWith(fmt.Sprint(week), "this week")
			if len(d.hist) > 0 {
				ui.Text("last "+rel(d.hist[0].At)+" on "+d.hist[0].Account).Style(small, s.SingleLine(true))
			} else {
				ui.Text("nothing yet").Style(small)
			}
		})
		card(1.6, func() {
			var yt, ig []float64
			var ytSum, igSum float64
			for _, a := range d.accts {
				switch a.Platform {
				case "youtube":
					yt = addInto(yt, ytViews(d, a.Name, 14))
				case "instagram":
					ig = addInto(ig, igLikes(d, a.Name, 14))
				}
			}
			for _, v := range yt {
				ytSum += v
			}
			for _, v := range ig {
				igSum += v
			}
			ui.Row().Style(rowS).Children(func() {
				ui.Text("Last 14 days").Style(label)
				ui.Spacer()
				dot(acctPalette[2], 6)
				ui.Text(short(int64(ytSum)) + " YT views").Style(small)
				dot(acctPalette[4], 6)
				ui.Text(short(int64(igSum)) + " IG likes").Style(small)
			})
			hover{h: 52, n: max(len(yt), len(ig)), draw: pairBars(yt, ig, acctPalette[2], acctPalette[4]), label: "chart last 14 days",
				tip: func(i int) (string, []tipRow) {
					n := max(len(yt), len(ig))
					day := time.Now().AddDate(0, 0, i-(n-1)).Format("Mon 2 Jan")
					return day, []tipRow{
						{acctPalette[2], "YouTube views", short(int64(at(yt, i)))},
						{acctPalette[4], "Instagram likes", short(int64(at(ig, i)))},
					}
				}}.show()
		})
	})
}

func addInto(a, b []float64) []float64 {
	if a == nil {
		a = make([]float64, len(b))
	}
	for i := range b {
		a[i] += b[i]
	}
	return a
}

func count(accts []accounts.Account, platform string) int {
	n := 0
	for _, a := range accts {
		if a.Platform == platform {
			n++
		}
	}
	return n
}

func bigWith(n, unit string) {
	ui.Row().Style(rowS, s.Align(s.End)).Children(func() {
		ui.Text(n).Style(bigNum)
		ui.Text(unit).Style(small, s.Padding(0, 0, 5, 0))
	})
}

func accountCard(d snap, a accounts.Account, col s.Color) {
	ui.Column().Style(cardS, s.Grow(1), s.Basis(200), s.MinWidth(190)).Children(func() {
		ui.Row().Style(rowS).Children(func() {
			dot(col, 8)
			ui.Text(a.Name).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.Basis(0))
			ui.Text(platformShort(a.Platform)).Style(s.FontSize(10.5), s.FontWeight(s.Semibold), s.TextColor(sub), s.Background(panel2), s.Padding(2, 6), s.Radius(5))
		})
		var big, unit, l1, l2 string
		var line []float64
		var delta int64
		var hasDelta bool
		switch a.Platform {
		case "youtube":
			unit = "subs"
			line = ytViews(d, a.Name, 28)
			if st, ok := d.stats.YT[a.Name]; ok {
				big, l1 = short(st.Subscribers), short(st.Views)+" views all time"
				delta, hasDelta = feed.FollowerChange("youtube:"+a.Name, st.Subscribers)
			}
			var v28 float64
			for _, v := range line {
				v28 += v
			}
			l2 = "28d  " + short(int64(v28)) + " views"
		case "instagram":
			unit = "followers"
			line = igLikes(d, a.Name, 30)
			if p, ok := d.stats.IGProf[a.Name]; ok {
				big, l1 = short(p.Followers), fmt.Sprintf("%d posts all time", p.Media)
				delta, hasDelta = feed.FollowerChange("instagram:"+a.Name, p.Followers)
			}
			n, likes := 0, int64(0)
			for _, p := range recentPosts(d, 30) {
				if p.platform == "instagram" && p.account == a.Name {
					n++
				}
			}
			for _, v := range line {
				likes += int64(v)
			}
			l2 = fmt.Sprintf("30d  %s  ·  %s likes", plural(n, "post", "posts"), short(likes))
		default:
			unit, l1, l2 = "", a.Who, "login "+a.Login
		}
		ui.Row().Style(rowS, s.Align(s.End), s.Gap(6)).Children(func() {
			if big == "" {
				big = "–"
			}
			ui.Text(big).Style(bigNum)
			ui.Text(unit).Style(small, s.Padding(0, 0, 5, 0))
			if hasDelta && delta != 0 {
				ui.Box().Style(s.Padding(0, 0, 6, 0)).Children(func() {
					if delta > 0 {
						chip(fmt.Sprintf("+%d", delta), good, goodBg)
					} else {
						chip(fmt.Sprint(delta), bad, badBg)
					}
				})
			}
		})
		what := "views"
		if a.Platform == "instagram" {
			what = "likes"
		}
		hover{h: 34, at: sparkAt(len(line)), draw: spark(line, col), label: "chart " + a.Name,
			tip: func(i int) (string, []tipRow) {
				day := time.Now().AddDate(0, 0, i-(len(line)-1)).Format("Mon 2 Jan")
				return day, []tipRow{{col, what, short(int64(line[i]))}}
			}}.show()
		if e := d.netErr[a.Key()]; e != "" {
			ui.Text(e).Style(s.FontSize(11.5), s.TextColor(bad), s.MaxLines(2))
			return
		}
		ui.Text(l1).Style(small, s.SingleLine(true))
		ui.Text(l2).Style(small, s.TextColor(faint), s.SingleLine(true))
	})
}

// hiddenYT holds the YouTube accounts switched off in the views chart.
var hiddenYT = ui.NewSignal("")

func viewsBody(d snap, days int, h float32, head func()) {
	{
		ui.Dynamic(func() {
			off := hiddenYT.Get()
			cardHeadX(fmt.Sprintf("YouTube views, last %d days", days), "click a name to hide it", head)
			var ss []series
			ui.Row().Style(rowS, s.Gap(6)).Children(func() {
				for i, a := range d.accts {
					if a.Platform != "youtube" {
						continue
					}
					col := acctPalette[i%len(acctPalette)]
					key := "|" + a.Name + "|"
					hidden := strings.Contains(off, key)
					if !hidden {
						ss = append(ss, series{a.Name, ytViews(d, a.Name, days), col})
					}
					fg, dc := ink, col
					if hidden {
						fg, dc = faint, faint
					}
					ui.Row().Style(rowS, s.Gap(6), s.Padding(3, 8), s.Radius(7), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(panel2))).
						Label("Show or hide " + a.Name).Focusable().
						OnClick(func() {
							if hidden {
								hiddenYT.Set(strings.Replace(off, key, "", 1))
							} else {
								hiddenYT.Set(off + key)
							}
						}).
						Children(func() {
							dot(dc, 7)
							ui.Text(a.Name).Style(small, s.TextColor(fg))
						})
				}
			})
			if len(d.stats.Days) == 0 {
				msg := "Loading..."
				switch {
				case d.stats.NoWatch:
					msg = "Daily views need a YouTube login with the analytics permission: postr auth youtube"
				case !d.netLoading:
					msg = "No daily views yet"
				}
				ui.Box().Style(s.Height(h), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Text(msg).Style(small) })
			} else {
				hover{h: h, n: days, draw: stacked(ss, days), label: "chart youtube views",
					tip: func(i int) (string, []tipRow) {
						day := time.Now().AddDate(0, 0, i-(days-1)).Format("Mon 2 Jan")
						var rows []tipRow
						tot := 0.0
						for k := len(ss) - 1; k >= 0; k-- {
							v := at(ss[k].vals, i)
							tot += v
							rows = append(rows, tipRow{ss[k].col, ss[k].name, short(int64(v))})
						}
						if len(ss) > 1 {
							rows = append(rows, tipRow{label: "Total", value: short(int64(tot))})
						}
						if tot == 0 && i >= days-3 {
							day += "  (YouTube lags ~2 days)"
						}
						return day, rows
					}}.show()
			}
			ui.Row().Style(rowS).Children(func() {
				now := time.Now()
				ui.Text(now.AddDate(0, 0, -(days - 1)).Format("Jan 2")).Style(tiny)
				ui.Spacer()
				ui.Text(now.AddDate(0, 0, -days/2).Format("Jan 2")).Style(tiny)
				ui.Spacer()
				ui.Text(now.Format("Jan 2")).Style(tiny)
			})
		})
	}
}

// at reads vals[i], 0 past the end.
func at(vals []float64, i int) float64 {
	if i < 0 || i >= len(vals) {
		return 0
	}
	return vals[i]
}

func shareBody(d snap, days int, size float32, head func()) {
	{
		cardHeadX("Posts by account", fmt.Sprintf("%d days", days), head)
		per := map[string]int{}
		total := 0
		for _, p := range recentPosts(d, days) {
			per[p.platform+":"+p.account]++
			total++
		}
		type row struct {
			name string
			n    int
			col  s.Color
		}
		var rows []row
		for i, a := range d.accts {
			if n := per[a.Key()]; n > 0 {
				rows = append(rows, row{a.Name, n, acctPalette[i%len(acctPalette)]})
			}
		}
		sort.SliceStable(rows, func(a, b int) bool { return rows[a].n > rows[b].n })
		ui.Row().Style(rowS, s.Gap(18), s.Grow(1)).Children(func() {
			var parts []slice
			for _, r := range rows {
				parts = append(parts, slice{float64(r.n), r.col})
			}
			hover{h: size, w: size, at: donutAt(parts), draw: donut(parts), label: "chart posts by account",
				overlay: func(i int) {
					big, what := fmt.Sprint(total), "posts"
					if i >= 0 && i < len(rows) {
						big, what = fmt.Sprintf("%d%%", rows[i].n*100/total), rows[i].name
					}
					ui.Column().Style(s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(1)).Children(func() {
						ui.Text(big).Style(s.FontSize(22), s.FontWeight(s.Bold), s.TextColor(ink))
						ui.Text(what).Style(s.FontSize(10.5), s.TextColor(sub), s.SingleLine(true), s.MaxWidth(104))
					})
				}}.show()
			ui.Column().Style(s.Gap(7), s.Grow(1)).Children(func() {
				if total == 0 {
					ui.Text(fmt.Sprintf("No posts in %d days", days)).Style(small)
				}
				for _, r := range rows {
					ui.Row().Style(rowS).Children(func() {
						dot(r.col, 7)
						ui.Text(r.name).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.Basis(0))
						ui.Text(fmt.Sprintf("%d%%", r.n*100/total)).Style(small)
					})
				}
			})
		})
	}
}

func upNextBody(d snap, page *ui.Signal[string], n0 int, head func()) {
	{
		w := waiting(d.jobs)
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Up next").Style(h2)
			ui.Spacer()
			ui.Text(plural(w, "waiting", "waiting")).Style(small)
			ui.Text("See all").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(brand), s.Cursor(s.CursorPointer)).
				Focusable().OnClick(func() { page.Set("queue") })
			if head != nil {
				head()
			}
		})
		n := 0
		for _, j := range d.jobs {
			if j.Status != queue.Pending || n == n0 {
				continue
			}
			n++
			jobRow(d, j, n == 1)
		}
		if n == 0 {
			empty("Nothing queued. Schedule a folder with postr in a terminal.")
		}
	}
}

func jobRow(d snap, j *queue.Job, first bool) {
	col := acctPalette[accountColor(d.accts, jobPlatform(j), jobAccount(j))]
	ui.Row().Style(rowS, s.Gap(12), s.Padding(4, 6), s.Margin(0, -6), s.Radius(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2))).
		OnClick(func() { openJob.Set(j.ID) }).Tooltip("open, edit or reschedule").Children(func() {
		ui.Column().Style(s.Width(52), s.Gap(1)).Children(func() {
			ui.Text(j.At.Local().Format("Mon 2")).Style(s.FontSize(11), s.TextColor(sub))
			ui.Text(j.At.Local().Format("15:04")).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(ink))
		})
		ui.Box().Style(s.Width(36), s.Height(36), s.Radius(8)).Draw(thumbTile(col, jobVideo(j)))
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
			ui.Text(jobText(j)).Style(body, s.SingleLine(true))
			ui.Row().Style(rowS, s.Gap(6)).Children(func() {
				dot(col, 6)
				ui.Text(jobAccount(j)).Style(small)
			})
		})
		if first {
			chip(rel(j.At), brand, brand.Alpha(0.12))
		}
	})
}

func topBody(d snap, days, n int, head func()) {
	{
		cardHeadX("Top YouTube posts", fmt.Sprintf("views, %d days", days), head)
		var yt []pst
		for _, p := range recentPosts(d, days) {
			if p.platform == "youtube" {
				yt = append(yt, p)
			}
		}
		sort.Slice(yt, func(a, b int) bool { return yt[a].views > yt[b].views })
		if len(yt) == 0 {
			empty(fmt.Sprintf("No YouTube posts in %d days", days))
		}
		for i, p := range yt {
			if i == n {
				break
			}
			col := acctPalette[accountColor(d.accts, "youtube", p.account)]
			ui.Column().Style(s.Gap(5), s.Padding(5, 8), s.Margin(0, -8), s.Radius(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(panel2))).
				Label("Open " + p.title).Focusable().OnClick(func() { openURL(p.url) }).
				Tooltip(p.at.Local().Format("Mon 2 Jan") + " · " + p.account + " · click to open").Children(func() {
				ui.Row().Style(rowS).Children(func() {
					ui.Text(p.title).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.Basis(0))
					ui.Text(short(p.views)).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink))
				})
				ui.Box().Style(s.Height(5), s.Width(s.Fill)).Draw(meter(float64(p.views)/float64(max(yt[0].views, 1)), col))
			})
		}
	}
}

func daysBody(d snap, weeks int, h float32, head func()) {
	{
		cardHeadX("Posting days", fmt.Sprintf("%d weeks", weeks), head)
		days := postDays(d.hist)
		// columns are weeks starting Monday, the last one this week
		now := time.Now().Local()
		off := (int(now.Weekday()) + 6) % 7
		start := time.Date(now.Year(), now.Month(), now.Day()-off-(weeks-1)*7, 0, 0, 0, 0, time.Local)
		counts := make([]int, weeks*7)
		for i := range counts {
			counts[i] = days[dayKey(start.AddDate(0, 0, i))]
		}
		hover{h: h, at: heatAt(weeks), draw: heat(counts, weeks), label: "chart posting days",
			tip: func(i int) (string, []tipRow) {
				t := start.AddDate(0, 0, i)
				if t.After(now) {
					return "", nil
				}
				if counts[i] == 0 {
					return t.Format("Mon 2 Jan"), []tipRow{{label: "nothing posted"}}
				}
				return t.Format("Mon 2 Jan"), []tipRow{{brand, "posted", plural(counts[i], "post", "posts")}}
			},
			click: func(i int) {
				calMonth.Set(start.AddDate(0, 0, i).Format("2006-01"))
				zoom.Set("")
				goPage("calendar")
			}}.show()
		run, best, cur := 0, 0, 0
		for i := 0; i <= weeks*7-7+off; i++ {
			if counts[i] > 0 {
				cur++
				best = max(best, cur)
			} else {
				cur = 0
			}
		}
		run = cur
		if counts[weeks*7-7+off] == 0 && run == 0 && weeks*7-8+off >= 0 {
			// today not posted yet: yesterday's run still counts
			for i := weeks*7 - 8 + off; i >= 0 && counts[i] > 0; i-- {
				run++
			}
		}
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Run").Style(small)
			ui.Text(plural(run, "day", "days")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink))
			ui.Spacer()
			ui.Text("Best").Style(small)
			ui.Text(plural(best, "day", "days")).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink))
		})
	}
}
