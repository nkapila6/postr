package main

// The week strip and month calendar on Home. Both read the same timeline as
// the list: every account's posts plus the queue.

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func dayKey(t time.Time) string { return t.Local().Format("2006-01-02") }

func midnight(t time.Time) time.Time {
	y, mo, d := t.Local().Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, time.Local)
}

// byDay groups timeline items per local day, earliest first within the day.
func byDay(items []tlItem) map[string][]tlItem {
	out := map[string][]tlItem{}
	for _, it := range items {
		if it.at.IsZero() {
			continue
		}
		k := dayKey(it.at)
		out[k] = append(out[k], it)
	}
	for k, v := range out {
		for i := 1; i < len(v); i++ {
			for j := i; j > 0 && v[j].at.Before(v[j-1].at); j-- {
				v[j], v[j-1] = v[j-1], v[j]
			}
		}
		out[k] = v
	}
	return out
}

func (m *app) itemColor(it tlItem) lipgloss.Style {
	c := m.st.platformColor(strings.Split(it.platform, ",")[0])
	if c == nil {
		c = m.st.accentC
	}
	return lipgloss.NewStyle().Foreground(c)
}

// weekStrip draws seven days from today (moved by < and > a week at a time),
// each a small box with its posts.
func (m *app) weekStrip(days map[string][]tlItem, mw int) string {
	start := midnight(time.Now()).AddDate(0, 0, 7*m.weekOff)
	w := max(12, mw/7)
	inner := w - 4 // border and padding
	const lines = 4
	var boxes []string
	today := dayKey(time.Now())
	for i := 0; i < 7; i++ {
		d := start.AddDate(0, 0, i)
		k := dayKey(d)
		hs := m.st.muted.Bold(true)
		border := m.st.lineC
		if k == today {
			hs = lipgloss.NewStyle().Background(m.st.accentC).Foreground(lipgloss.Color("#FFFFFF")).Bold(true)
			border = m.st.accentC
		}
		// wide boxes get one line per post, narrow ones two (time, then title)
		per := 1
		if inner < 24 {
			per = 2
		}
		its := days[k]
		var body []string
		for j, it := range its {
			if len(body)+per > lines || (len(body)+2*per > lines && j < len(its)-1) {
				body = append(body, m.st.muted.Render(fmt.Sprintf("+%d more", len(its)-j)))
				break
			}
			dot := m.itemColor(it).Render("●") + " " + m.st.muted.Render(it.at.Local().Format("15:04"))
			if per == 1 {
				body = append(body, dot+" "+oneLine(it.title, inner-9))
			} else {
				body = append(body, dot, oneLine(it.title, inner))
			}
		}
		if len(its) == 0 {
			body = append(body, m.st.muted.Render("nothing"))
		}
		box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
			Width(w).Height(lines+3).MaxHeight(lines+3).Padding(0, 1).
			Render(hs.Render(d.Format("Mon 02")) + "\n" + strings.Join(body, "\n"))
		boxes = append(boxes, box)
	}
	out := lipgloss.JoinHorizontal(lipgloss.Top, boxes...)
	m.anchor("week", out)
	m.weekW = w
	m.weekPer = 1
	if inner < 24 {
		m.weekPer = 2
	}
	return out
}

// monthGrid draws the month of m.calDay, Monday first, with the selected day
// highlighted and a dot per post.
func (m *app) monthGrid(days map[string][]tlItem, mw, mh int) string {
	sel := midnight(m.calDay)
	first := time.Date(sel.Year(), sel.Month(), 1, 0, 0, 0, 0, time.Local)
	offset := (int(first.Weekday()) + 6) % 7 // Monday = 0
	start := first.AddDate(0, 0, -offset)
	weeks := 6
	if offset+daysIn(first) <= 35 {
		weeks = 5
	}
	cw := max(10, (mw-2)/7)
	ch := max(2, min(5, (mh-3)/weeks))

	var b strings.Builder
	b.WriteString(m.st.section.Render(first.Format("January 2006")) +
		m.st.muted.Render("   arrows move  < > month  t today  enter open the day  c back to the list") + "\n")
	var head []string
	for _, d := range []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"} {
		head = append(head, m.st.muted.Width(cw).Render(" "+d))
	}
	b.WriteString(strings.Join(head, "") + "\n")

	today := dayKey(time.Now())
	for wk := 0; wk < weeks; wk++ {
		var cells []string
		for i := 0; i < 7; i++ {
			d := start.AddDate(0, 0, wk*7+i)
			k := dayKey(d)
			its := days[k]
			num := fmt.Sprintf(" %2d", d.Day())
			style := lipgloss.NewStyle().Width(cw).Height(ch)
			numS := lipgloss.NewStyle()
			switch {
			case d.Month() != first.Month():
				numS = m.st.muted
			case d.Before(midnight(time.Now())):
				numS = m.st.muted
			}
			if k == today {
				numS = lipgloss.NewStyle().Foreground(m.st.accentC).Bold(true)
				num += " today"
			}
			var dots strings.Builder
			for j, it := range its {
				if j >= cw-4 {
					dots.WriteString(m.st.muted.Render("+"))
					break
				}
				dots.WriteString(m.itemColor(it).Render("●"))
			}
			lines := []string{numS.Render(num), " " + dots.String()}
			for j := 0; j < ch-2 && j < len(its); j++ {
				lines = append(lines, " "+m.st.muted.Render(oneLine(its[j].title, cw-2)))
			}
			cell := strings.Join(lines, "\n")
			if d.Equal(sel) {
				style = style.Background(m.st.bgC).Bold(true).
					BorderStyle(lipgloss.NormalBorder()).BorderLeft(true).BorderForeground(m.st.accentC).Width(cw)
			}
			cells = append(cells, style.Render(cell))
		}
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, cells...) + "\n")
	}
	out := strings.TrimRight(b.String(), "\n")
	m.anchor("cal", out)
	m.calStart, m.calCW, m.calCH, m.calWeeks = start, cw, ch, weeks
	return out
}

func daysIn(first time.Time) int { return first.AddDate(0, 1, -1).Day() }

// keyCalendar handles keys while Home shows the month. It reports whether it used the key.
func (m *app) keyCalendar(key string, days map[string][]tlItem) (tea.Cmd, bool) {
	move := func(n int) {
		m.calDay = midnight(m.calDay).AddDate(0, 0, n)
	}
	switch key {
	case "left", "h":
		move(-1)
	case "right", "l":
		move(1)
	case "up", "k":
		move(-7)
	case "down", "j":
		move(7)
	case "<", ",":
		m.calDay = midnight(m.calDay).AddDate(0, -1, 0)
	case ">", ".":
		m.calDay = midnight(m.calDay).AddDate(0, 1, 0)
	case "t":
		m.calDay = midnight(time.Now())
	case "enter":
		m.openDay(days[dayKey(m.calDay)])
	default:
		return nil, false
	}
	return nil, true
}

// openDay lists one day's posts; picking one opens it.
func (m *app) openDay(its []tlItem) {
	d := m.calDay
	if len(its) == 0 {
		m.flash = "nothing on " + d.Format("Mon Jan 02")
		return
	}
	var acts []string
	for _, it := range its {
		acts = append(acts, it.at.Local().Format("15:04")+" "+oneLine(it.title, 23))
	}
	acts = append(acts, "Back")
	var body strings.Builder
	for _, it := range its {
		fmt.Fprintf(&body, "%s  %s %s  %s\n%s\n\n", it.at.Local().Format("15:04"), platformName(strings.Split(it.platform, ",")[0]),
			it.account, it.state, it.title)
	}
	m.openDetail(itemDetail{
		title:   d.Format("Monday, January 2"),
		facts:   []string{m.st.muted.Render(fmt.Sprintf("%d post(s)", len(its)))},
		body:    strings.TrimSpace(body.String()),
		actions: acts,
		do: func(a string) tea.Cmd {
			for i, x := range acts {
				if x == a && i < len(its) && its[i].open != nil {
					its[i].open()
				}
			}
			return nil
		},
	})
}
