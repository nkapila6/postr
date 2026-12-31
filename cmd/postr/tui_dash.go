package main

// The stats dashboard at the top of Home: one tile per account, then charts
// of the last 30 days drawn with tuios.dev/plot.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"tuios.dev/plot"

	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

const dashDays = 30

// dpost is a published post flattened across platforms.
type dpost struct {
	platform, account, title, id string
	at                           time.Time
	views, likes, comments       int64
}

func (m *app) dashPosts() []dpost {
	var out []dpost
	for acc, vids := range m.ytVids {
		for _, v := range vids {
			t, err := time.Parse(time.RFC3339, v.Published)
			if err != nil || v.Scheduled() {
				continue
			}
			out = append(out, dpost{"youtube", acc, v.Title, v.ID, t, v.Views, v.Likes, v.Comments})
		}
	}
	for acc, media := range m.igMedia {
		for _, x := range media {
			t, err := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp)
			if err != nil {
				continue
			}
			out = append(out, dpost{"instagram", acc, firstLine(x.Caption), x.ID, t, m.astats.Ins[x.ID].Views, x.Likes, x.Comments})
		}
	}
	return out
}

// perDay buckets values into the last n days, oldest first.
func perDay(n int, add func(put func(t time.Time, v float64))) ([]float64, []string) {
	start := midnight(time.Now()).AddDate(0, 0, -n+1)
	vals := make([]float64, n)
	labels := make([]string, n)
	for i := range labels {
		labels[i] = start.AddDate(0, 0, i).Format("Jan 02")
	}
	add(func(t time.Time, v float64) {
		if i := int(midnight(t.Local()).Sub(start).Hours() / 24); i >= 0 && i < n {
			vals[i] += v
		}
	})
	return vals, labels
}

func signed(n int64) string {
	if n > 0 {
		return "+" + short(int(n))
	}
	return short(int(n))
}

func (m *app) dashTiles(mw int) string {
	monthAgo := time.Now().AddDate(0, 0, -dashDays)
	posts := m.dashPosts()
	var tiles []func(int) string
	for _, a := range m.home.accounts {
		if a.platform == "linkedin" {
			continue
		}
		var recent, likes int64
		for _, p := range posts {
			if p.platform == a.platform && p.account == a.name && p.at.After(monthAgo) {
				recent++
				likes += p.likes
			}
		}
		var total, unit, allTime, month string
		var delta int64
		var hasDelta bool
		monthly := fmt.Sprintf("30d  %s · %s likes", plural(int(recent), "post"), short(int(likes)))
		switch a.platform {
		case "youtube":
			if st, ok := m.astats.YT[a.name]; ok {
				total, unit = short(int(st.Subscribers)), " subs"
				delta, hasDelta = feed.FollowerChange("youtube:"+a.name, st.Subscribers)
				allTime = short(int(st.Views)) + " views all time"
			}
			month = monthly
			if days := m.astats.Days[a.name]; len(days) > 0 {
				var mins, views int64
				for _, d := range days {
					mins += d.Minutes
					views += d.Views
				}
				month = fmt.Sprintf("28d  %s views · %.0fh watched", short(int(views)), float64(mins)/60)
			}
		case "instagram":
			if p, ok := m.astats.IGProf[a.name]; ok {
				total, unit = short(int(p.Followers)), " followers"
				delta, hasDelta = feed.FollowerChange("instagram:"+a.name, p.Followers)
				allTime = fmt.Sprintf("%d posts all time", p.Media)
			}
			month = monthly
		}
		a := a
		tiles = append(tiles, func(w int) string {
			c := m.acctColor(a.platform, a.name)
			title := lipgloss.NewStyle().Foreground(c).Render("● ") + m.st.muted.Render(oneLine(platformShort(a.platform)+" "+a.name, max(4, w-8)))
			big := m.st.muted.Render("...")
			if total != "" {
				big = m.st.h1.Render(total) + m.st.muted.Render(unit) + m.delta(delta, hasDelta)
			}
			return m.tile(title, big, []string{allTime, month}, w)
		})
	}
	if len(tiles) == 0 {
		return ""
	}
	return tileRows(mw, 30, tiles)
}

// delta is a week's change as a small green or red arrow; nothing for no
// change or no history yet.
func (m *app) delta(d int64, ok bool) string {
	switch {
	case !ok || d == 0:
		return ""
	case d > 0:
		return " " + m.st.ok.Render("▲"+short(int(d)))
	}
	return " " + m.st.bad.Render("▼"+short(int(-d)))
}

// todayStrip is one line on what's happening: posting now, the next three
// posts, and anything stuck.
func (m *app) todayStrip(mw int) string {
	var parts []string
	if p, ok := status.Publishing(time.Now()); ok {
		parts = append(parts, m.st.accent.Bold(true).Render("posting now ")+oneLine(p.What, 50))
	} else {
		parts = append(parts, m.st.muted.Render("nothing posting"))
	}
	// the timeline, so videos YouTube publishes by itself count too
	var next []tlItem
	for _, it := range m.timeline() {
		if (it.state == "queued" || it.state == "scheduled") && it.at.After(time.Now()) {
			next = append(next, it)
		}
	}
	failed, held := 0, 0
	for _, j := range m.jobs {
		if j.Status == queue.Failed && j.Duplicate {
			held++
		} else if j.Status == queue.Failed {
			failed++
		}
	}
	sort.SliceStable(next, func(a, b int) bool { return next[a].at.Before(next[b].at) })
	if len(next) > 0 {
		var ups []string
		for _, it := range next[:min(3, len(next))] {
			at := it.at.Local().Format("Mon 15:04")
			if dayKey(it.at) == dayKey(time.Now()) {
				at = it.at.Local().Format("15:04")
			}
			p := strings.Split(it.platform, ",")[0]
			ups = append(ups, m.st.muted.Render(at+" ")+lipgloss.NewStyle().Foreground(m.acctColor(p, it.account)).Render(it.account))
		}
		parts = append(parts, m.st.muted.Render("next ")+strings.Join(ups, m.st.muted.Render(", ")))
	}
	if failed > 0 {
		parts = append(parts, m.st.bad.Render(plural(failed, "failed post")))
	}
	if held > 0 {
		parts = append(parts, m.st.warn.Render(fmt.Sprintf("%d held as duplicates", held)))
	}
	if failed+held > 0 {
		parts[len(parts)-1] += m.st.muted.Render(", see Queue (5)")
	}
	line := strings.Join(parts, m.st.muted.Render("   ·   "))
	if lipgloss.Width(line) > mw {
		return oneLine(stripANSI(line), mw)
	}
	return line
}

// legend is a row of coloured account names for a chart.
func (m *app) legend(keys []string, plat, acc map[string]string) string {
	var out []string
	for _, k := range keys {
		out = append(out, lipgloss.NewStyle().Foreground(m.acctColor(plat[k], acc[k])).Render("● ")+m.st.muted.Render(k))
	}
	return strings.Join(out, "  ")
}

// dashCharts is the row of charts: views by day, who's posting, and the
// best posts of the month.
func (m *app) dashCharts(mw int) string {
	const h = 9
	posts := m.dashPosts()
	box := func(title string, body string, w int) string {
		return lipgloss.NewStyle().Width(w).Render(m.st.section.Render(title) + "\n" + body)
	}
	var cols []string
	left := mw

	// views per day, stacked by account: real daily numbers from YouTube
	// Analytics when the login allows it, otherwise each post's views put
	// on the day it went out
	lw := min(70, max(36, mw*2/5))
	byAcc := map[string][]float64{}
	var labels []string
	title := "Views, last 30 days"
	if len(m.astats.Days) > 0 {
		for acc, days := range m.astats.Days {
			byAcc[acc], labels = perDay(dashDays, func(put func(time.Time, float64)) {
				for _, d := range days {
					put(d.Date, float64(d.Views))
				}
			})
		}
		title += "  (YouTube, by day)"
	} else {
		for _, p := range posts {
			if p.platform == "youtube" && byAcc[p.account] == nil {
				acc := p.account
				byAcc[acc], labels = perDay(dashDays, func(put func(time.Time, float64)) {
					for _, q := range posts {
						if q.platform == "youtube" && q.account == acc {
							put(q.at, float64(q.views))
						}
					}
				})
			}
		}
		title += "  (by the day each post went out)"
	}
	accs := make([]string, 0, len(byAcc))
	for a := range byAcc {
		accs = append(accs, a)
	}
	sort.Slice(accs, func(a, b int) bool { return m.acctIndex("youtube", accs[a]) < m.acctIndex("youtube", accs[b]) })
	// each band sits on the ones before it; the tallest draws first so the
	// lower ones paint over it
	var series []plot.Series
	run := make([]float64, dashDays)
	plat, accName := map[string]string{}, map[string]string{}
	for _, a := range accs {
		for i, v := range byAcc[a] {
			run[i] += v
		}
		series = append([]plot.Series{{Name: a, Values: append([]float64(nil), run...), Role: m.acctRole("youtube", a)}}, series...)
		plat[a], accName[a] = "youtube", a
	}
	legend := m.legend(accs, plat, accName)
	area := plot.Line{Series: series, Labels: labels, Fill: true, Axis: true}
	cols = append(cols, box(title, legend+"\n"+m.draw(area.Draw(lw, h-1, chartMode)), lw+2))
	left -= lw + 2

	// posts by account this month
	if left >= 34 {
		pw := min(40, left)
		cnt := map[string]int{}
		plat, acc := map[string]string{}, map[string]string{}
		monthAgo := time.Now().AddDate(0, 0, -dashDays)
		for _, p := range posts {
			if p.at.After(monthAgo) {
				k := platformShort(p.platform) + " " + p.account
				cnt[k]++
				plat[k], acc[k] = p.platform, p.account
			}
		}
		keys := make([]string, 0, len(cnt))
		for k := range cnt {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(a, b int) bool { return rank(cnt[keys[a]], cnt[keys[b]], keys[a], keys[b]) })
		var vals []float64
		var roles []plot.Role
		for _, k := range keys {
			vals = append(vals, float64(cnt[k]))
			roles = append(roles, m.acctRole(plat[k], acc[k]))
		}
		pie := plot.Pie{Values: vals, Labels: keys, Roles: roles, Donut: true}
		cols = append(cols, box("Posts by account, 30 days", m.draw(pie.Draw(pw, h, chartMode)), pw+2))
		left -= pw + 2
	}

	// top posts of the month, scaled to the best one
	if left >= 40 {
		tw := left - 1
		monthAgo := time.Now().AddDate(0, 0, -dashDays)
		var top []dpost
		for _, p := range posts {
			if p.at.After(monthAgo) && p.platform == "youtube" {
				top = append(top, p)
			}
		}
		sort.Slice(top, func(a, b int) bool { return rank(top[a].views, top[b].views, top[a].id, top[b].id) })
		top = top[:min(h, len(top))]
		g := plot.NewGrid(tw, h)
		bw := min(12, tw/5)
		// columns only as wide as their widest entry, so titles get the room
		numW, subW := 1, 0
		for _, p := range top {
			numW = max(numW, len(short(int(p.views))))
			if n := m.astats.Subs[p.id]; n != 0 {
				subW = max(subW, len(signed(n))+1)
			}
		}
		tx := bw + 1 + numW + subW + 1
		for i, p := range top {
			bar := plot.InlineBar{Value: float64(p.views), Max: float64(top[0].views), Role: m.acctRole("youtube", p.account), Track: true}
			paste(g, bar.Draw(bw, 1, chartMode), 0, i)
			g.TextRight(bw+1+numW, i, short(int(p.views)), plot.Fg, false)
			if n := m.astats.Subs[p.id]; n != 0 {
				g.TextRight(bw+1+numW+subW, i, signed(n), plot.Success, false)
			}
			g.Text(tx, i, oneLine(p.title, max(4, tw-tx)), plot.Mute, false)
		}
		cols = append(cols, box("Top YouTube posts, 30 days", m.draw(g), tw))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cols...)
}

// dashPulse is a mirrored strip: posts sent per day above the line, likes
// they've picked up below it.
func (m *app) dashPulse(mw int) string {
	posts := m.dashPosts()
	sent, _ := perDay(dashDays*2, func(put func(time.Time, float64)) {
		for _, p := range posts {
			put(p.at, 1)
		}
	})
	likes, _ := perDay(dashDays*2, func(put func(time.Time, float64)) {
		for _, p := range posts {
			put(p.at, float64(p.likes))
		}
	})
	mr := plot.Mirror{
		Up:    plot.Series{Name: "posts", Values: sent, Role: plot.Series1},
		Down:  plot.Series{Name: "likes", Values: likes, Role: platformRole("instagram")},
		Peaks: true, Stats: true,
	}
	w := min(mw, 120)
	return m.st.section.Render("Posting pulse, 60 days") + m.st.muted.Render("   posts sent above, the likes they got below, newest at the right") + "\n" +
		m.draw(mr.Draw(w, 6, chartMode))
}

// dashNotes says what more data a new login would unlock.
func (m *app) dashNotes() string {
	var n []string
	if m.astats.NoWatch {
		n = append(n, "watch time: log in to YouTube again (Accounts, 6) to allow analytics")
	}
	if m.astats.NoInsights {
		n = append(n, "Instagram views and reach need the insights permission on the token")
	}
	if len(n) == 0 {
		return ""
	}
	return m.st.muted.Render(strings.Join(n, "   ·   "))
}

// paste copies a chart grid into a bigger one at x, y.
func paste(dst, src *plot.Grid, x, y int) {
	for sy := 0; sy < src.H && y+sy < dst.H; sy++ {
		for sx := 0; sx < src.W && x+sx < dst.W; sx++ {
			dst.Cells[(y+sy)*dst.W+x+sx] = src.At(sx, sy)
		}
	}
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// sourceName turns YouTube's traffic source codes into plain words.
var sourceName = map[string]string{
	"SHORTS": "Shorts feed", "YT_SEARCH": "YouTube search", "EXT_URL": "other sites",
	"YT_OTHER_PAGE": "other YouTube pages", "NO_LINK_OTHER": "direct or unknown",
	"SUBSCRIBER": "subscriptions", "YT_CHANNEL": "your channel page", "NOTIFICATION": "notifications",
	"RELATED_VIDEO": "suggested videos", "PLAYLIST": "playlists", "YT_PLAYLIST_PAGE": "playlist pages",
	"END_SCREEN": "end screens", "HASHTAGS": "hashtags", "NO_LINK_EMBEDDED": "embeds",
	"ADVERTISING": "ads", "SOUND_PAGE": "sound pages", "CAMPAIGN_CARD": "cards",
	"ANNOTATION": "cards", "LIVE_REDIRECT": "live redirects", "SHORTS_CONTENT_LINKS": "links in Shorts",
	"VIDEO_REMIXES": "remixes", "IMMERSIVE_LIVE": "live", "PRODUCT_PAGE": "product pages",
}

// dashReach is where YouTube views came from: the traffic sources as a donut,
// and countries on a world map with the top few listed.
func (m *app) dashReach(mw int) string {
	if len(m.astats.Traffic) == 0 && len(m.astats.Countries) == 0 {
		return ""
	}
	const h = 11
	var cols []string
	left := mw
	if len(m.astats.Traffic) > 0 {
		keys := make([]string, 0, len(m.astats.Traffic))
		for k := range m.astats.Traffic {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(a, b int) bool {
			return rank(m.astats.Traffic[keys[a]], m.astats.Traffic[keys[b]], keys[a], keys[b])
		})
		var vals []float64
		var labels []string
		var all int64
		for _, k := range keys {
			all += m.astats.Traffic[k]
		}
		for _, k := range keys {
			if all > 0 && float64(m.astats.Traffic[k])*200 < float64(all) {
				continue // would read 0%
			}
			vals = append(vals, float64(m.astats.Traffic[k]))
			labels = append(labels, or(sourceName[k], strings.ToLower(strings.ReplaceAll(k, "_", " "))))
		}
		pw := min(50, left)
		pie := plot.Pie{Values: vals, Labels: labels, Donut: true}
		cols = append(cols, lipgloss.NewStyle().Width(pw+2).Render(
			m.st.section.Render("Where YouTube views come from, 28 days")+"\n"+m.draw(pie.Draw(pw, h, chartMode))))
		left -= pw + 2
	}
	if len(m.astats.Countries) > 0 && left >= 50 {
		vals := map[string]float64{}
		keys := make([]string, 0, len(m.astats.Countries))
		for k, v := range m.astats.Countries {
			if v > 0 {
				vals[k] = float64(v)
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(a, b int) bool { return rank(vals[keys[a]], vals[keys[b]], keys[a], keys[b]) })
		listW := 32
		mapW := min(72, left-listW-2)
		// land faded toward the background and the data in the top shades,
		// so countries with views stand out even when there are only two
		world := plot.Map{Values: vals, Log: true, Land: plot.Fade(plot.Mute, 3), Ramp: []plot.Role{plot.Heat3, plot.Heat4, plot.Heat5}}
		_, rows := world.Fit(mapW, h, chartMode)
		g := plot.NewGrid(mapW+2+listW, h)
		paste(g, world.Draw(mapW, rows, chartMode), 0, 0)
		total := 0.0
		for _, v := range vals {
			total += v
		}
		shown := 0
		for _, k := range keys {
			if vals[k]*200 >= total {
				shown++
			}
		}
		for i, k := range keys[:min(h, shown)] {
			g.Text(mapW+2, i, oneLine(or(countryName[strings.ToUpper(k)], k), listW-12), plot.Fg, true)
			g.TextRight(mapW+2+listW, i, fmt.Sprintf("%s  %2.0f%%", short(int(vals[k])), vals[k]*100/total), plot.Mute, false)
		}
		cols = append(cols, lipgloss.NewStyle().Width(g.W+2).Render(m.st.section.Render("Views by country, 28 days")+"\n"+m.draw(g)))
		left -= g.W + 2
	}

	return lipgloss.JoinHorizontal(lipgloss.Top, cols...)
}

// subsList ranks every YouTube video by subscribers gained, all time.
func (m *app) subsList(w, h int) string {
	title := map[string]string{}
	for _, vids := range m.ytVids {
		for _, v := range vids {
			title[v.ID] = v.Title
		}
	}
	ids := make([]string, 0, len(m.astats.Subs))
	for id, n := range m.astats.Subs {
		if n > 0 {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(a, b int) bool { return rank(m.astats.Subs[ids[a]], m.astats.Subs[ids[b]], ids[a], ids[b]) })
	g := plot.NewGrid(w, h)
	for i, id := range ids[:min(h, len(ids))] {
		g.TextRight(4, i, signed(m.astats.Subs[id]), plot.Success, true)
		g.Text(5, i, oneLine(or(title[id], or(m.astats.Titles[id], id)), w-5), plot.Fg, false)
	}
	return m.draw(g)
}

// fullDashboard is Home's default view: every stat in one scrollable page.
func (m *app) fullDashboard(mw int) string {
	var parts []string
	add := func(s string) {
		if s != "" {
			parts = append(parts, s)
		}
	}
	add(m.dashTiles(mw))
	add(m.dashCharts(mw))
	add(m.dashReach(mw))
	if len(m.astats.Subs) > 0 {
		add(m.st.section.Render("Videos that brought subscribers") + m.st.muted.Render("   all time") + "\n" + m.subsList(min(mw, 100), 10))
	}
	add(m.dashActivity(mw))
	add(m.dashBestTimes())
	add(m.dashPulse(mw))
	add(m.dashNotes())
	return strings.Join(parts, "\n\n")
}

// dashActivity is the activity heatmap next to what's going out next.
func (m *app) dashActivity(mw int) string {
	posts := map[string]int{}
	from := midnight(time.Now()).AddDate(0, 0, -7*heatWeeks)
	var next []tlItem
	for _, it := range m.timeline() {
		if it.at.After(time.Now()) {
			next = append(next, it)
			continue
		}
		if !it.at.IsZero() && it.at.After(from) && it.job == nil {
			posts[dayKey(it.at)]++
		}
	}
	longest, current := streaks(posts)
	heat := m.st.section.Render("Posts per day, 26 weeks") + m.st.muted.Render(fmt.Sprintf("   run %d days, best %d", current, longest)) + "\n" + m.heatGrid(posts)
	hw := lipgloss.Width(heat) + 4
	if mw-hw < 40 {
		return heat
	}
	sort.Slice(next, func(a, b int) bool {
		if !next[a].at.Equal(next[b].at) {
			return next[a].at.Before(next[b].at)
		}
		return next[a].account+next[a].title < next[b].account+next[b].title
	})
	var b strings.Builder
	b.WriteString(m.st.section.Render("Up next") + m.st.muted.Render(fmt.Sprintf("   %d waiting, v for the full list", len(next))) + "\n")
	w := mw - hw
	for _, it := range next[:min(10, len(next))] {
		p := strings.Split(it.platform, ",")[0]
		acc := lipgloss.NewStyle().Foreground(m.acctColor(p, it.account)).Render(fmt.Sprintf("%-16s", oneLine(it.account, 16)))
		b.WriteString(m.st.muted.Render(fmt.Sprintf("%-14s", when(it.at))) + " " + acc + " " + oneLine(it.title, max(10, w-33)) + "\n")
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(hw).Render(heat), strings.TrimRight(b.String(), "\n"))
}

// dashBestTimes is one line per account: the hour its posts do best at.
func (m *app) dashBestTimes() string {
	var lines []string
	line := func(label, what string, pts map[int][]int, c lipgloss.Style) {
		hs := bestHours(pts)
		if len(hs) == 0 {
			return
		}
		h := hs[0]
		lines = append(lines, c.Render(fmt.Sprintf("%-22s", label))+fmt.Sprintf(" best around %02d:00", h.hour)+
			m.st.muted.Render(fmt.Sprintf("   avg %s %s over %d posts", short(h.total/h.posts), what, h.posts)))
	}
	accs := make([]string, 0, len(m.ytVids))
	for a := range m.ytVids {
		accs = append(accs, a)
	}
	sort.Strings(accs)
	for _, acc := range accs {
		pts := map[int][]int{}
		for _, v := range m.ytVids[acc] {
			if t, err := time.Parse(time.RFC3339, v.Published); err == nil && !v.Scheduled() && time.Since(t) > 48*time.Hour {
				pts[t.Local().Hour()] = append(pts[t.Local().Hour()], int(v.Views))
			}
		}
		line("YT "+acc, "views", pts, lipgloss.NewStyle().Foreground(m.acctColor("youtube", acc)))
	}
	accs = accs[:0]
	for a := range m.igMedia {
		accs = append(accs, a)
	}
	sort.Strings(accs)
	for _, acc := range accs {
		pts := map[int][]int{}
		for _, x := range m.igMedia[acc] {
			if t, err := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp); err == nil && time.Since(t) > 48*time.Hour {
				pts[t.Local().Hour()] = append(pts[t.Local().Hour()], int(x.Likes))
			}
		}
		line("IG "+acc, "likes", pts, lipgloss.NewStyle().Foreground(m.acctColor("instagram", acc)))
	}
	if len(lines) == 0 {
		return ""
	}
	return m.st.section.Render("Best times") + m.st.muted.Render("   B for the weekday by hour map") + "\n" + strings.Join(lines, "\n")
}

// rank orders by value, biggest first, and by name on a tie. Map order is
// random in Go, so without the tie-break equal entries swap on every redraw.
func rank[T int | int64 | float64](va, vb T, ka, kb string) bool {
	if va != vb {
		return va > vb
	}
	return ka < kb
}
