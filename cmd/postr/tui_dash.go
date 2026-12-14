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
)

const dashDays = 30

// dpost is a published post flattened across platforms.
type dpost struct {
	platform, account, title string
	at                       time.Time
	views, likes, comments   int64
}

func (m *app) dashPosts() []dpost {
	var out []dpost
	for acc, vids := range m.ytVids {
		for _, v := range vids {
			t, err := time.Parse(time.RFC3339, v.Published)
			if err != nil || v.Scheduled() {
				continue
			}
			out = append(out, dpost{"youtube", acc, v.Title, t, v.Views, v.Likes, v.Comments})
		}
	}
	for acc, media := range m.igMedia {
		for _, x := range media {
			t, err := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp)
			if err != nil {
				continue
			}
			out = append(out, dpost{"instagram", acc, firstLine(x.Caption), t, m.astats.ins[x.ID].Views, x.Likes, x.Comments})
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
	var tiles []string
	accs := m.home.accounts
	n := 0
	for _, a := range accs {
		if a.platform != "linkedin" {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	cw := max(22, (mw-2*n)/n)
	monthAgo := time.Now().AddDate(0, 0, -dashDays)
	posts := m.dashPosts()
	for _, a := range accs {
		var big, small string
		var recent, likes int64
		for _, p := range posts {
			if p.platform == a.platform && p.account == a.name && p.at.After(monthAgo) {
				recent++
				likes += p.likes
			}
		}
		switch a.platform {
		case "youtube":
			st, ok := m.astats.yt[a.name]
			if !ok {
				big = "..."
			} else {
				big = short(int(st.Subscribers)) + " subs"
				if d, ok := followerChange("youtube:"+a.name, st.Subscribers); ok {
					big += " " + signed(d)
				}
				small = short(int(st.Views)) + " views all time"
			}
			if days := m.astats.days[a.name]; len(days) > 0 {
				var mins, views int64
				for _, d := range days {
					mins += d.Minutes
					views += d.Views
				}
				small += fmt.Sprintf("\n%s views, %.0fh watched in 28d", short(int(views)), float64(mins)/60)
			} else {
				small += fmt.Sprintf("\n%s, %s likes in 30d", plural(int(recent), "post"), short(int(likes)))
			}
		case "instagram":
			p, ok := m.astats.igProf[a.name]
			if !ok {
				big = "..."
			} else {
				big = short(int(p.Followers)) + " followers"
				if d, ok := followerChange("instagram:"+a.name, p.Followers); ok {
					big += " " + signed(d)
				}
				small = fmt.Sprintf("%d posts all time", p.Media)
			}
			small += fmt.Sprintf("\n%s, %s likes in 30d", plural(int(recent), "post"), short(int(likes)))
		default:
			continue
		}
		tiles = append(tiles, m.card(platformShort(a.platform)+" "+a.name, big, small, m.st.platformColor(a.platform), cw), " ")
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, tiles...)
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

	// views per day: real daily numbers from YouTube Analytics when the login
	// allows it, otherwise each post's views put on the day it went out
	lw := min(70, max(36, mw*2/5))
	var series []plot.Series
	var labels []string
	title := "Views, last 30 days"
	if len(m.astats.days) > 0 {
		vals, lab := perDay(dashDays, func(put func(time.Time, float64)) {
			for _, days := range m.astats.days {
				for _, d := range days {
					put(d.Date, float64(d.Views))
				}
			}
		})
		series, labels = []plot.Series{{Name: "YouTube views", Values: vals, Role: platformRole("youtube")}}, lab
		title += "  (YouTube, by day)"
	} else {
		yt, lab := perDay(dashDays, func(put func(time.Time, float64)) {
			for _, p := range posts {
				if p.platform == "youtube" {
					put(p.at, float64(p.views))
				}
			}
		})
		series, labels = []plot.Series{{Name: "YouTube", Values: yt, Role: platformRole("youtube")}}, lab
		title += "  (by the day each post went out)"
	}
	area := plot.Line{Series: series, Labels: labels, Fill: true, Axis: true}
	cols = append(cols, box(title, m.draw(area.Draw(lw, h, chartMode)), lw+2))
	left -= lw + 2

	// posts by account this month
	if left >= 34 {
		pw := min(40, left)
		cnt := map[string]int{}
		plat := map[string]string{}
		monthAgo := time.Now().AddDate(0, 0, -dashDays)
		for _, p := range posts {
			if p.at.After(monthAgo) {
				k := platformShort(p.platform) + " " + p.account
				cnt[k]++
				plat[k] = p.platform
			}
		}
		keys := make([]string, 0, len(cnt))
		for k := range cnt {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(a, b int) bool { return cnt[keys[a]] > cnt[keys[b]] })
		var vals []float64
		var roles []plot.Role
		used := map[string]int{}
		for _, k := range keys {
			vals = append(vals, float64(cnt[k]))
			// a second account on the same platform gets a faded shade
			roles = append(roles, plot.Fade(platformRole(plat[k]), used[plat[k]]))
			used[plat[k]]++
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
		sort.Slice(top, func(a, b int) bool { return top[a].views > top[b].views })
		top = top[:min(h, len(top))]
		g := plot.NewGrid(tw, h)
		bw := min(16, tw/4)
		for i, p := range top {
			bar := plot.InlineBar{Value: float64(p.views), Max: float64(top[0].views), Role: platformRole("youtube"), Track: true}
			paste(g, bar.Draw(bw, 1, chartMode), 0, i)
			g.TextRight(bw+7, i, short(int(p.views)), plot.Fg, false)
			g.Text(bw+8, i, oneLine(p.title, tw-bw-8), plot.Mute, false)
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
	if m.astats.noWatch {
		n = append(n, "watch time: log in to YouTube again (Accounts, 6) to allow analytics")
	}
	if m.astats.noInsights {
		n = append(n, "Instagram views and reach need the insights permission on the token")
	}
	if len(n) == 0 {
		return ""
	}
	return m.st.muted.Render(strings.Join(n, "   ·   "))
}

// dashboard is the whole block, sized to fit `room` rows. It drops the
// biggest pieces first on short terminals.
func (m *app) dashboard(mw, room int) (string, int) {
	var parts []string
	used := 0
	add := func(s string) bool {
		h := lipgloss.Height(s)
		if s == "" || used+h > room {
			return false
		}
		parts = append(parts, s)
		used += h
		return true
	}
	add(m.dashTiles(mw))
	add(m.dashCharts(mw))
	add(m.dashReach(mw))
	add(m.dashPulse(mw))
	if notes := m.dashNotes(); notes != "" {
		add(notes)
	}
	return strings.Join(parts, "\n"), used + max(0, len(parts)-1)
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
	if len(m.astats.traffic) == 0 && len(m.astats.countries) == 0 {
		return ""
	}
	const h = 11
	var cols []string
	left := mw
	if len(m.astats.traffic) > 0 {
		keys := make([]string, 0, len(m.astats.traffic))
		for k := range m.astats.traffic {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(a, b int) bool { return m.astats.traffic[keys[a]] > m.astats.traffic[keys[b]] })
		var vals []float64
		var labels []string
		for _, k := range keys {
			vals = append(vals, float64(m.astats.traffic[k]))
			labels = append(labels, or(sourceName[k], strings.ToLower(strings.ReplaceAll(k, "_", " "))))
		}
		pw := min(50, left)
		pie := plot.Pie{Values: vals, Labels: labels, Donut: true}
		cols = append(cols, lipgloss.NewStyle().Width(pw+2).Render(
			m.st.section.Render("Where YouTube views come from, 28 days")+"\n"+m.draw(pie.Draw(pw, h, chartMode))))
		left -= pw + 2
	}
	if len(m.astats.countries) > 0 && left >= 50 {
		vals := map[string]float64{}
		keys := make([]string, 0, len(m.astats.countries))
		for k, v := range m.astats.countries {
			if v > 0 {
				vals[k] = float64(v)
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(a, b int) bool { return vals[keys[a]] > vals[keys[b]] })
		listW := 16
		mapW := min(72, left-listW-2)
		world := plot.Map{Values: vals, Log: true}
		_, rows := world.Fit(mapW, h, chartMode)
		g := plot.NewGrid(mapW+2+listW, h)
		paste(g, world.Draw(mapW, rows, chartMode), 0, 0)
		total := 0.0
		for _, v := range vals {
			total += v
		}
		for i, k := range keys[:min(h, len(keys))] {
			g.Text(mapW+2, i, k, plot.Fg, true)
			g.TextRight(mapW+2+listW, i, fmt.Sprintf("%s  %2.0f%%", short(int(vals[k])), vals[k]*100/total), plot.Mute, false)
		}
		cols = append(cols, m.st.section.Render("Views by country, 28 days")+"\n"+m.draw(g))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cols...)
}
