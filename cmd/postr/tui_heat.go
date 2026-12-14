package main

// A GitHub-style grid of the last half year: one square per day, darker
// when more went out (or got more views).

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

const heatWeeks = 26

// blend mixes two colours, t from 0 (a) to 1 (b).
func blend(a, b color.Color, t float64) color.Color {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	mix := func(x, y uint32) uint8 { return uint8((float64(x>>8)*(1-t) + float64(y>>8)*t)) }
	return color.RGBA{mix(ar, br), mix(ag, bg), mix(ab, bb), 255}
}

// heatLevels picks 4 cut points from the non-zero values so a few huge days
// don't wash everything else out.
func heatLevels(vals map[string]int) [4]int {
	var xs []int
	for _, v := range vals {
		if v > 0 {
			xs = append(xs, v)
		}
	}
	sort.Ints(xs)
	var cut [4]int
	for i := range cut {
		if len(xs) > 0 {
			cut[i] = xs[min(len(xs)-1, len(xs)*i/4)]
		}
	}
	return cut
}

func (m *app) heatGrid(vals map[string]int) string {
	end := midnight(time.Now())
	// columns are Monday-first weeks, the last one holding today
	start := end.AddDate(0, 0, -((int(end.Weekday())+6)%7)-7*(heatWeeks-1))
	cut := heatLevels(vals)
	shade := func(v int) string {
		if v == 0 {
			return lipgloss.NewStyle().Foreground(m.st.lineC).Render("·")
		}
		lv := 0
		for i, c := range cut {
			if v >= c {
				lv = i
			}
		}
		return lipgloss.NewStyle().Foreground(blend(m.st.lineC, m.st.accentC, 0.35+0.65*float64(lv)/3)).Render("■")
	}
	var b strings.Builder
	head := []rune(strings.Repeat(" ", heatWeeks*2))
	for w := 0; w < heatWeeks; w++ {
		d := start.AddDate(0, 0, 7*w)
		if w == 0 || d.AddDate(0, 0, -7).Month() != d.Month() {
			copy(head[w*2:], []rune(d.Format("Jan")))
		}
	}
	b.WriteString("     " + m.st.muted.Render(string(head)) + "\n")
	for wd := 0; wd < 7; wd++ {
		label := map[int]string{0: "Mon", 2: "Wed", 4: "Fri", 6: "Sun"}[wd]
		b.WriteString(m.st.muted.Render(fmt.Sprintf("%-4s ", label)))
		for w := 0; w < heatWeeks; w++ {
			d := start.AddDate(0, 0, 7*w+wd)
			if d.After(end) {
				b.WriteString("  ")
				continue
			}
			b.WriteString(shade(vals[dayKey(d)]) + " ")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// streaks finds the longest run of days with a post, and the run ending today
// (or yesterday, so a day isn't "broken" before it's over).
func streaks(posts map[string]int) (longest, current int) {
	end := midnight(time.Now())
	run := 0
	for d := end.AddDate(0, 0, -7*heatWeeks); !d.After(end); d = d.AddDate(0, 0, 1) {
		if posts[dayKey(d)] > 0 {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	for d := end; posts[dayKey(d)] > 0 || (d.Equal(end) && posts[dayKey(d)] == 0); d = d.AddDate(0, 0, -1) {
		if posts[dayKey(d)] > 0 {
			current++
		} else if !d.Equal(end) {
			break
		}
		if d.Before(end.AddDate(0, 0, -400)) {
			break
		}
	}
	return longest, current
}

func (m *app) heatView() {
	posts, score := map[string]int{}, map[string]int{}
	weekday := map[time.Weekday]int{}
	total := 0
	from := midnight(time.Now()).AddDate(0, 0, -7*heatWeeks)
	for _, it := range m.timeline() {
		if it.at.IsZero() || it.at.After(time.Now()) || it.at.Before(from) || it.job != nil {
			continue
		}
		posts[dayKey(it.at)]++
		score[dayKey(it.at)] += it.score
		weekday[it.at.Local().Weekday()]++
		total++
	}
	longest, current := streaks(posts)
	best, bestN := time.Monday, -1
	for d, n := range weekday {
		if n > bestN {
			best, bestN = d, n
		}
	}
	var b strings.Builder
	b.WriteString(m.st.section.Render("Posts per day") + "\n" + m.heatGrid(posts) + "\n")
	b.WriteString(m.st.section.Render("Views and likes, by the day the post went out") + "\n" + m.heatGrid(score))
	facts := []string{
		fmt.Sprintf("%d posts in the last %d weeks, across every account", total, heatWeeks),
		fmt.Sprintf("longest run %d days in a row, current run %d", longest, current),
	}
	if bestN > 0 {
		facts = append(facts, fmt.Sprintf("you post most on %ss (%d)", best, bestN))
	}
	m.openDetail(itemDetail{
		title:   "Activity",
		facts:   []string{m.st.muted.Render(strings.Join(facts, "   "))},
		body:    strings.TrimRight(b.String(), "\n"),
		raw:     true,
		actions: []string{"Back"},
	})
}
