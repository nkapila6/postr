package main

// Lanes: one row per account, one column per day, so it's easy to see who
// posts when, where the gaps are, and when two platforms drift apart.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type laneState struct {
	row, col, off int // cursor, and weeks moved with < >
	// layout from the last frame, for the mouse
	labelW, cellW, cols, start int
	accts                      []string
	first                      time.Time
}

const laneLabel = 20

// laneAccounts lists every account that has something in the timeline,
// YouTube first, in a stable order.
func laneAccounts(items []tlItem) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		for _, p := range strings.Split(it.platform, ",") {
			k := p + ":" + it.account
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	order := map[string]int{"youtube": 0, "instagram": 1, "linkedin": 2}
	slices.SortFunc(out, func(a, b string) int {
		pa, _, _ := strings.Cut(a, ":")
		pb, _, _ := strings.Cut(b, ":")
		if order[pa] != order[pb] {
			return order[pa] - order[pb]
		}
		return strings.Compare(a, b)
	})
	return out
}

// laneCells groups items by account and day.
func laneCells(items []tlItem) map[string]map[string][]tlItem {
	out := map[string]map[string][]tlItem{}
	for _, it := range items {
		if it.at.IsZero() {
			continue
		}
		for _, p := range strings.Split(it.platform, ",") {
			k := p + ":" + it.account
			if out[k] == nil {
				out[k] = map[string][]tlItem{}
			}
			out[k][dayKey(it.at)] = append(out[k][dayKey(it.at)], it)
		}
	}
	return out
}

func (m *app) lanesView(items []tlItem, mw, mh int) string {
	l := &m.lanes
	l.accts = laneAccounts(items)
	cells := laneCells(items)
	l.labelW, l.cellW = laneLabel, 3
	l.cols = max(7, (mw-l.labelW-1)/l.cellW)
	// a week of history on the left, the rest ahead
	l.first = midnight(time.Now()).AddDate(0, 0, -7+7*l.off)
	l.row = min(max(0, l.row), max(0, len(l.accts)-1))
	if l.col == 0 && l.off == 0 && l.start == 0 {
		l.col = 7 // today
	}
	l.col = min(max(0, l.col), l.cols-1)
	today := dayKey(time.Now())

	var b strings.Builder
	b.WriteString(m.st.section.Render("Lanes") + m.st.muted.Render("   one row per account, one column per day   < > week   t today   L back") + "\n")
	// month names over the first column and each 1st, day numbers below
	mrow := []rune(strings.Repeat(" ", l.cols*l.cellW))
	for c := 0; c < l.cols; c++ {
		if d := l.first.AddDate(0, 0, c); c == 0 || d.Day() == 1 {
			copy(mrow[c*l.cellW:], []rune(d.Format("Jan")))
		}
	}
	months := strings.Repeat(" ", l.labelW) + m.st.accent.Render(string(mrow))
	nums := strings.Repeat(" ", l.labelW)
	for c := 0; c < l.cols; c++ {
		d := l.first.AddDate(0, 0, c)
		st := m.st.muted
		switch {
		case dayKey(d) == today:
			st = lipgloss.NewStyle().Foreground(m.st.accentC).Bold(true)
		case d.Weekday() == time.Saturday || d.Weekday() == time.Sunday:
			st = lipgloss.NewStyle().Foreground(m.st.lineC)
		}
		nums += st.Render(fmt.Sprintf("%2d ", d.Day()))
	}
	b.WriteString(months + "\n" + nums + "\n")

	var grid []string
	for r, acct := range l.accts {
		p, name, _ := strings.Cut(acct, ":")
		label := lipgloss.NewStyle().Foreground(m.acctColor(p, name)).Render("● "+platformShort(p)) + " " + oneLine(name, l.labelW-7)
		line := lipgloss.NewStyle().Width(l.labelW).Render(label)
		for c := 0; c < l.cols; c++ {
			d := l.first.AddDate(0, 0, c)
			its := cells[acct][dayKey(d)]
			cell := m.laneCell(p, name, its, d)
			if r == l.row && c == l.col {
				cell = lipgloss.NewStyle().Reverse(true).Render(mouseAnsiRe.ReplaceAllString(cell, ""))
			}
			line += cell
		}
		grid = append(grid, line)
	}
	if len(grid) == 0 {
		return b.String() + m.st.muted.Render("Nothing posted or queued yet.")
	}
	g := strings.Join(grid, "\n")
	m.anchor("lanes", g)
	b.WriteString(g + "\n\n")
	b.WriteString(m.st.muted.Render(strings.Repeat(" ", l.labelW)+"● one post   2 two or more   ○ already out   · nothing") + "\n\n")
	b.WriteString(m.laneDetail(cells))
	return b.String()
}

func platformShort(p string) string {
	return map[string]string{"youtube": "YT", "instagram": "IG", "linkedin": "LI"}[p]
}

func (m *app) laneCell(platform, name string, its []tlItem, d time.Time) string {
	if len(its) == 0 {
		return m.st.muted.Render(" · ")
	}
	c := lipgloss.NewStyle().Foreground(m.acctColor(platform, name))
	for _, it := range its {
		switch it.state {
		case "failed":
			c = lipgloss.NewStyle().Foreground(m.st.badC)
		case "held":
			if c.GetForeground() != m.st.badC {
				c = lipgloss.NewStyle().Foreground(m.st.warnC)
			}
		}
	}
	mark := "●"
	if d.Before(midnight(time.Now())) {
		mark = "○"
		c = c.Faint(true)
	}
	if len(its) > 1 {
		mark = fmt.Sprint(min(9, len(its)))
		c = c.Bold(true)
	}
	return " " + c.Render(mark) + " "
}

// laneDetail lists what's in the selected cell.
func (m *app) laneDetail(cells map[string]map[string][]tlItem) string {
	l := &m.lanes
	if l.row >= len(l.accts) {
		return ""
	}
	acct := l.accts[l.row]
	d := l.first.AddDate(0, 0, l.col)
	its := cells[acct][dayKey(d)]
	head := accountLabel(acct) + ", " + d.Format("Mon Jan 02")
	if len(its) == 0 {
		return m.st.section.Render(head) + m.st.muted.Render("   nothing")
	}
	var b strings.Builder
	b.WriteString(m.st.section.Render(head) + m.st.muted.Render(fmt.Sprintf("   %d post(s), enter opens", len(its))) + "\n")
	for _, it := range its[:min(4, len(its))] {
		b.WriteString(fmt.Sprintf("  %s  %s  %s\n", m.st.accent.Render(it.at.Local().Format("15:04")),
			lipgloss.NewStyle().Foreground(m.stateColor(it.state)).Render(fmt.Sprintf("%-9s", it.state)), oneLine(it.title, 70)))
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m *app) keyLanes(key string, items []tlItem) tea.Cmd {
	l := &m.lanes
	switch key {
	case "left", "h":
		if l.col == 0 {
			l.off--
			l.col = 6
		} else {
			l.col--
		}
	case "right", "l":
		if l.col >= l.cols-1 {
			l.off++
			l.col = l.cols - 7
		} else {
			l.col++
		}
	case "up", "k":
		l.row = max(0, l.row-1)
	case "down", "j":
		l.row = min(len(l.accts)-1, l.row+1)
	case "<", ",":
		l.off--
	case ">", ".":
		l.off++
	case "t":
		l.off, l.col = 0, 7
	case "enter":
		return m.openLane(items)
	}
	return nil
}

func (m *app) openLane(items []tlItem) tea.Cmd {
	l := &m.lanes
	if l.row >= len(l.accts) {
		return nil
	}
	d := l.first.AddDate(0, 0, l.col)
	its := laneCells(items)[l.accts[l.row]][dayKey(d)]
	m.calDay = d
	m.openDay(its)
	return nil
}

// clickLanes selects a cell, or opens it when it was already selected.
func (m *app) clickLanes(ms tea.Mouse) tea.Cmd {
	l := &m.lanes
	y, ok := m.at("lanes")
	if !ok || ms.Y < y || ms.Y >= y+len(l.accts) || ms.X-1 < l.labelW {
		return nil
	}
	r, c := ms.Y-y, (ms.X-1-l.labelW)/l.cellW
	if c >= l.cols {
		return nil
	}
	m.hit = true
	if r == l.row && c == l.col && !m.selectOnly {
		items := m.timeline()
		return m.openOnRelease(ms, func() tea.Cmd { return m.openLane(items) })
	}
	l.row, l.col = r, c
	return nil
}
