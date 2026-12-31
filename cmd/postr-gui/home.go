package main

import (
	"fmt"
	"sort"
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
}

func recentPosts(d snap, days int) []pst {
	cut := time.Now().AddDate(0, 0, -days)
	var out []pst
	for acc, vids := range d.yt {
		for _, v := range vids {
			t, err := time.Parse(time.RFC3339, v.Published)
			if err == nil && !v.Scheduled() && t.After(cut) {
				out = append(out, pst{"youtube", acc, v.Title, t, v.Views})
			}
		}
	}
	for acc, hit := range d.ig {
		for _, m := range hit.Media {
			t, err := time.Parse(igTime, m.Timestamp)
			if err == nil && t.After(cut) {
				out = append(out, pst{"instagram", acc, m.Caption, t, d.stats.Ins[m.ID].Views})
			}
		}
	}
	return out
}

func homePage(page *ui.Signal[string]) {
	d := get()
	summaryRow(d)
	if len(d.accts) > 0 {
		ui.Row().Style(s.Gap(14), s.Align(s.Stretch), s.Wrap(true)).Children(func() {
			for i, a := range d.accts {
				// LinkedIn has no numbers to show here, like the TUI
				if a.Platform != "linkedin" {
					accountCard(d, a, acctPalette[i%len(acctPalette)])
				}
			}
		})
	}
	ui.Row().Style(s.Gap(14), s.Align(s.Stretch)).Children(func() {
		viewsCard(d)
		shareCard(d)
	})
	ui.Row().Style(s.Gap(14), s.Align(s.Stretch)).Children(func() {
		upNextCard(d, page)
		topCard(d)
		daysCard(d)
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
			ui.Box().Style(s.Height(52), s.Width(s.Fill)).Draw(pairBars(yt, ig, acctPalette[2], acctPalette[4]))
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
		ui.Box().Style(s.Height(34), s.Width(s.Fill)).Draw(spark(line, col))
		if e := d.netErr[a.Key()]; e != "" {
			ui.Text(e).Style(s.FontSize(11.5), s.TextColor(bad), s.MaxLines(2))
			return
		}
		ui.Text(l1).Style(small, s.SingleLine(true))
		ui.Text(l2).Style(small, s.TextColor(faint), s.SingleLine(true))
	})
}

func viewsCard(d snap) {
	card(2.2, func() {
		cardHead("YouTube views, last 30 days", "by day")
		var ss []series
		ui.Row().Style(rowS, s.Gap(14)).Children(func() {
			for i, a := range d.accts {
				if a.Platform != "youtube" {
					continue
				}
				col := acctPalette[i%len(acctPalette)]
				ss = append(ss, series{ytViews(d, a.Name, 30), col})
				ui.Row().Style(rowS, s.Gap(6)).Children(func() { dot(col, 7); ui.Text(a.Name).Style(small) })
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
			ui.Box().Style(s.Height(130), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Text(msg).Style(small) })
		} else {
			ui.Box().Style(s.Height(130), s.Width(s.Fill)).Draw(stacked(ss, 30))
		}
		ui.Row().Style(rowS).Children(func() {
			now := time.Now()
			ui.Text(now.AddDate(0, 0, -29).Format("Jan 2")).Style(tiny)
			ui.Spacer()
			ui.Text(now.AddDate(0, 0, -15).Format("Jan 2")).Style(tiny)
			ui.Spacer()
			ui.Text(now.Format("Jan 2")).Style(tiny)
		})
	})
}

func shareCard(d snap) {
	card(1, func() {
		cardHead("Posts by account", "30 days")
		per := map[string]int{}
		total := 0
		for _, p := range recentPosts(d, 30) {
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
			ui.Box().Style(s.Width(128), s.Height(128)).Draw(donut(parts))
			ui.Column().Style(s.Gap(7), s.Grow(1)).Children(func() {
				if total == 0 {
					ui.Text("No posts in 30 days").Style(small)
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
	})
}

func upNextCard(d snap, page *ui.Signal[string]) {
	card(1.25, func() {
		w := waiting(d.jobs)
		ui.Row().Style(rowS).Children(func() {
			ui.Text("Up next").Style(h2)
			ui.Spacer()
			ui.Text(plural(w, "waiting", "waiting")).Style(small)
			ui.Text("See all").Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(brand), s.Cursor(s.CursorPointer)).
				Focusable().OnClick(func() { page.Set("queue") })
		})
		n := 0
		for _, j := range d.jobs {
			if j.Status != queue.Pending || n == 5 {
				continue
			}
			n++
			jobRow(d, j, n == 1)
		}
		if n == 0 {
			empty("Nothing queued. Schedule a folder with postr in a terminal.")
		}
	})
}

func jobRow(d snap, j *queue.Job, first bool) {
	col := acctPalette[accountColor(d.accts, jobPlatform(j), jobAccount(j))]
	ui.Row().Style(rowS, s.Gap(12), s.Padding(4, 0)).Children(func() {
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

func topCard(d snap) {
	card(1, func() {
		cardHead("Top YouTube posts", "views, 30 days")
		var yt []pst
		for _, p := range recentPosts(d, 30) {
			if p.platform == "youtube" {
				yt = append(yt, p)
			}
		}
		sort.Slice(yt, func(a, b int) bool { return yt[a].views > yt[b].views })
		if len(yt) == 0 {
			empty("No YouTube posts in 30 days")
		}
		for i, p := range yt {
			if i == 5 {
				break
			}
			col := acctPalette[accountColor(d.accts, "youtube", p.account)]
			ui.Column().Style(s.Gap(5), s.Padding(2, 0)).Children(func() {
				ui.Row().Style(rowS).Children(func() {
					ui.Text(p.title).Style(s.FontSize(12), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.Basis(0))
					ui.Text(short(p.views)).Style(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink))
				})
				ui.Box().Style(s.Height(5), s.Width(s.Fill)).Draw(meter(float64(p.views)/float64(max(yt[0].views, 1)), col))
			})
		}
	})
}

func daysCard(d snap) {
	card(1, func() {
		cardHead("Posting days", "26 weeks")
		days := postDays(d.hist)
		// columns are weeks starting Monday, the last one this week
		now := time.Now().Local()
		off := (int(now.Weekday()) + 6) % 7
		start := time.Date(now.Year(), now.Month(), now.Day()-off-25*7, 0, 0, 0, 0, time.Local)
		counts := make([]int, 26*7)
		for i := range counts {
			counts[i] = days[dayKey(start.AddDate(0, 0, i))]
		}
		ui.Box().Style(s.Height(118), s.Width(s.Fill)).Draw(heat(counts, 26))
		run, best, cur := 0, 0, 0
		for i := 0; i <= 26*7-7+off; i++ {
			if counts[i] > 0 {
				cur++
				best = max(best, cur)
			} else {
				cur = 0
			}
		}
		run = cur
		if counts[26*7-7+off] == 0 && run == 0 && 26*7-8+off >= 0 {
			// today not posted yet: yesterday's run still counts
			for i := 26*7 - 8 + off; i >= 0 && counts[i] > 0; i-- {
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
	})
}
