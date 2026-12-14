package main

import (
	"fmt"
	"strings"
	"time"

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
	return m.st.card.Width(w).Render(
		m.st.muted.Render("last 14 days, by posting day") + "\n" +
			line(lipgloss.NewStyle().Foreground(m.st.ytC), yt, ytN, "YT views") + "\n" +
			line(lipgloss.NewStyle().Foreground(m.st.igC), ig, igN, "IG likes"))
}
