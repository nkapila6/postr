package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"tuios.dev/plot"

	"charm.land/lipgloss/v2"
)

var sparkBars = []rune("▁▂▃▄▅▆▇█")

// spark draws one bar per value, scaled to the largest.
func spark(vals []int) string {
	top := 0
	for _, v := range vals {
		top = max(top, v)
	}
	var b strings.Builder
	for _, v := range vals {
		i := 0
		if top > 0 && v > 0 {
			i = min(len(sparkBars)-1, v*(len(sparkBars)-1)/top)
			i = max(i, 1) // a day with anything shows up
		}
		b.WriteRune(sparkBars[i])
	}
	return b.String()
}

func short(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// last14 buckets values by day over the last two weeks, oldest first.
func last14(add func(put func(t time.Time, v int))) ([]int, int) {
	vals := make([]int, 14)
	start := midnight(time.Now()).AddDate(0, 0, -13)
	total := 0
	add(func(t time.Time, v int) {
		d := int(midnight(t).Sub(start).Hours() / 24)
		if d >= 0 && d < 14 {
			vals[d] += v
			total += v
		}
	})
	return vals, total
}

// sparkCard is Home's fourth card: YouTube views and Instagram likes on
// what went out each of the last 14 days. These are totals per posting day,
// not views per day; the APIs postr uses don't give daily history.
func (m *app) sparkCard(w int, show bool) string {
	if !show {
		return ""
	}
	yt, ytN := last14(func(put func(time.Time, int)) {
		for _, vids := range m.ytVids {
			for _, v := range vids {
				if t, err := time.Parse(time.RFC3339, v.Published); err == nil && !v.Scheduled() {
					put(t, int(v.Views))
				}
			}
		}
	})
	ig, igN := last14(func(put func(time.Time, int)) {
		for _, media := range m.igMedia {
			for _, x := range media {
				if t, err := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp); err == nil {
					put(t, int(x.Likes))
				}
			}
		}
	})
	line := func(c lipgloss.Style, vals []int, n int, what string) string {
		return c.Render(spark(vals)) + m.st.muted.Render(" "+short(n)+" "+what)
	}
	return outerW(m.st.card, w).Render(
		m.st.muted.Render("last 14 days, by posting day") + "\n" +
			line(lipgloss.NewStyle().Foreground(m.st.ytC), yt, ytN, "YT views") + "\n" +
			line(lipgloss.NewStyle().Foreground(m.st.igC), ig, igN, "IG likes"))
}

type hourStat struct {
	hour, posts, total int
}

// bestHours ranks the hours of day an account's posts went out at by how
// they did on average. Hours with a single post are left out: one lucky
// post isn't a pattern.
func bestHours(points map[int][]int) []hourStat {
	var out []hourStat
	for h, vs := range points {
		if len(vs) < 2 {
			continue
		}
		s := hourStat{hour: h, posts: len(vs)}
		for _, v := range vs {
			s.total += v
		}
		out = append(out, s)
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a].total*out[b].posts, out[b].total*out[a].posts
		if x != y {
			return x > y
		}
		return out[a].hour < out[b].hour
	})
	return out
}

func (m *app) bestTimesView() {
	var b strings.Builder
	write := func(name, what string, pts map[int][]int, grid [7][24][]int) {
		hs := bestHours(pts)
		n := 0
		for _, vs := range pts {
			n += len(vs)
		}
		b.WriteString(name + m.st.muted.Render(fmt.Sprintf("   %d posts", n)) + "\n")
		if len(hs) == 0 {
			b.WriteString(m.st.muted.Render("  not enough posts yet; it needs a few at the same hour") + "\n\n")
			return
		}
		b.WriteString(m.weekHourHeat(grid) + "\n")
		top := hs[0].total / hs[0].posts
		for _, h := range hs[:min(5, len(hs))] {
			avg := h.total / h.posts
			bar := strings.Repeat("█", max(1, avg*20/max(1, top)))
			b.WriteString(fmt.Sprintf("  %02d:00  %-20s %s avg %s over %d posts\n", h.hour, bar, short(avg), what, h.posts))
		}
		b.WriteString("\n")
	}
	for acc, vids := range m.ytVids {
		pts := map[int][]int{}
		var grid [7][24][]int
		for _, v := range vids {
			if t, err := time.Parse(time.RFC3339, v.Published); err == nil && !v.Scheduled() && time.Since(t) > 48*time.Hour {
				t = t.Local()
				pts[t.Hour()] = append(pts[t.Hour()], int(v.Views))
				wd := (int(t.Weekday()) + 6) % 7
				grid[wd][t.Hour()] = append(grid[wd][t.Hour()], int(v.Views))
			}
		}
		write("YouTube "+acc, "views", pts, grid)
	}
	for acc, media := range m.igMedia {
		pts := map[int][]int{}
		var grid [7][24][]int
		for _, x := range media {
			if t, err := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp); err == nil && time.Since(t) > 48*time.Hour {
				t = t.Local()
				pts[t.Hour()] = append(pts[t.Hour()], int(x.Likes))
				wd := (int(t.Weekday()) + 6) % 7
				grid[wd][t.Hour()] = append(grid[wd][t.Hour()], int(x.Likes))
			}
		}
		write("Instagram "+acc, "likes", pts, grid)
	}
	m.openDetail(itemDetail{
		title:   "Best times to post",
		facts:   []string{m.st.muted.Render("Average views or likes by weekday and hour a post went out, your time. Blank means no posts then. Posts under 2 days old are left out; they're still growing.")},
		body:    strings.TrimRight(b.String(), "\n"),
		raw:     true,
		actions: []string{"Back"},
	})
}

// growth draws a post's numbers over time as a braille line chart, one
// point per snapshot, plus a line saying how much it grew.
func (m *app) growth(platform, id, what string) []string {
	rows := statSeries(platform, id)
	val := func(r statRow) int64 {
		if what == "views" {
			return r.Views
		}
		return r.Likes
	}
	if len(rows) < 2 {
		return []string{m.st.muted.Render(what + " over time: postr starts drawing this once it has seen the post on two different days")}
	}
	vals := make([]float64, len(rows))
	labels := make([]string, len(rows))
	for i, r := range rows {
		vals[i] = float64(val(r))
		labels[i] = r.At.Local().Format("Jan 02")
	}
	ln := plot.Line{
		Series: []plot.Series{{Name: what, Values: vals, Role: platformRole(platform)}},
		Labels: labels, Axis: true, Fill: true,
	}
	lines := strings.Split(m.draw(ln.Draw(60, 7, chartMode)), "\n")
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	first, last := rows[0], rows[len(rows)-1]
	return append(lines, m.st.muted.Render(fmt.Sprintf("  %s %s -> %s: %d -> %d (%s)", what,
		first.At.Local().Format("Jan 02"), last.At.Local().Format("Jan 02"), val(first), val(last), signed(val(last)-val(first)))))
}

// weekHourHeat shades each weekday and hour by the average a post sent then did.
func (m *app) weekHourHeat(grid [7][24][]int) string {
	vals := make([][]float64, 7)
	for d := range vals {
		vals[d] = make([]float64, 24)
		for h := range 24 {
			vs := grid[d][h]
			if len(vs) == 0 {
				vals[d][h] = math.NaN()
				continue
			}
			sum := 0
			for _, v := range vs {
				sum += v
			}
			vals[d][h] = float64(sum) / float64(len(vs))
		}
	}
	cols := make([]string, 24)
	for h := range cols {
		cols[h] = fmt.Sprintf("%02d:00", h)
	}
	hm := plot.Heatmap{
		Values:    vals,
		RowLabels: []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
		ColLabels: cols,
	}
	out := strings.Split(m.draw(hm.Draw(4+24*3, 10, chartMode)), "\n")
	for i := range out {
		out[i] = "  " + out[i]
	}
	return strings.Join(out, "\n")
}
