package main

// The day view: a day's posts as a grid of cards with their pictures,
// opened from the week strip or the month calendar.

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type dayView struct {
	date  time.Time
	items []tlItem
	sel   int
	// layout from the last frame, for the mouse
	cols, cardW, cardH, first int
}

const cardInner = 32 // a thumbnail is up to 32 columns wide

func (m *app) openDay(its []tlItem) {
	d := m.calDay
	if len(its) == 0 {
		m.flash = "nothing on " + d.Format("Mon Jan 02")
		return
	}
	m.day = dayView{date: d, items: its}
	m.scr = scrDay
}

func (m *app) dayCard(it tlItem, selected bool, picH int) string {
	var b strings.Builder
	pic := ""
	if it.thumb != "" {
		pic = m.thumbFor(it.thumb)
	}
	if pic == "" {
		pic = m.st.muted.Render(platformName(strings.Split(it.platform, ",")[0]) + ", no picture")
	}
	b.WriteString(lipgloss.NewStyle().Height(picH).MaxHeight(picH).Render(pic) + "\n")
	p := strings.Split(it.platform, ",")[0]
	b.WriteString(m.itemColor(it).Render("● ") + m.st.accent.Render(it.at.Local().Format("15:04")) + " " +
		lipgloss.NewStyle().Foreground(m.st.platformColor(p)).Render(platformName(p)) + " " + oneLine(it.account, 14) + "\n")
	b.WriteString(lipgloss.NewStyle().Foreground(m.stateColor(it.state)).Render(it.state))
	if it.stats != "" {
		b.WriteString(m.st.muted.Render("  " + it.stats))
	}
	b.WriteString("\n" + lipgloss.NewStyle().Width(cardInner).Height(2).MaxHeight(2).Bold(selected).Render(it.title))
	border := m.st.lineC
	if selected {
		border = m.st.accentC
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1).
		Width(cardInner + 4).Render(b.String())
}

func (m *app) viewDay(mw, mh int) string {
	d := &m.day
	head := m.st.section.Render(d.date.Format("Monday, January 2")) +
		m.st.muted.Render(fmt.Sprintf("   %d post(s)", len(d.items)))
	// pictures in a row share a height so the cards line up
	picH := 1
	for _, it := range d.items {
		if t, ok := m.thumbs[it.thumb]; ok && t.img != nil {
			picH = max(picH, t.rows)
		}
	}
	if m.imgs == imgOff {
		picH = 1
	}
	d.cardW = cardInner + 5
	d.cols = max(1, (mw-1)/d.cardW)
	d.cardH = picH + 4 + 2 + 1
	fit := max(1, (mh-3)/d.cardH)
	row := d.sel / d.cols
	d.first = max(0, row-fit+1) * d.cols
	var rows []string
	for i := d.first; i < len(d.items) && i < d.first+fit*d.cols; i += d.cols {
		var cards []string
		for j := i; j < min(len(d.items), i+d.cols); j++ {
			cards = append(cards, m.dayCard(d.items[j], j == d.sel, picH), " ")
		}
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, cards...))
	}
	grid := strings.Join(rows, "\n")
	m.anchor("daygrid", grid)
	more := ""
	if n := len(d.items) - (d.first + fit*d.cols); n > 0 {
		more = "\n" + m.st.muted.Render(fmt.Sprintf(" %d more below", n))
	}
	return head + "\n\n" + grid + more
}

func (m *app) updateDay(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	d := &m.day
	n := len(d.items)
	switch k.String() {
	case "right", "l", "tab":
		d.sel = min(n-1, d.sel+1)
	case "left", "h", "shift+tab":
		d.sel = max(0, d.sel-1)
	case "down", "j":
		d.sel = min(n-1, d.sel+max(1, d.cols))
	case "up", "k":
		d.sel = max(0, d.sel-max(1, d.cols))
	case "esc", "q":
		m.scr = scrMain
	case "<", ",", ">", ".":
		step := 1
		if s := k.String(); s == "<" || s == "," {
			step = -1
		}
		m.calDay = m.calDay.AddDate(0, 0, step)
		its := byDay(m.timeline())[dayKey(m.calDay)]
		m.day = dayView{date: m.calDay, items: its}
		if len(its) == 0 {
			m.day.items = nil
		}
	case "w":
		if d.sel < n {
			m.openURL(d.items[d.sel].url)
		}
	case "enter":
		return m, m.openDayItem(d.sel)
	}
	return m, nil
}

func (m *app) openDayItem(i int) tea.Cmd {
	if i < 0 || i >= len(m.day.items) || m.day.items[i].open == nil {
		return nil
	}
	m.day.items[i].open()
	if m.scr == scrDetail {
		m.detBack = scrDay
	}
	return nil
}

// clickDay selects a card, or opens it when it was already selected.
func (m *app) clickDay(ms tea.Mouse) tea.Cmd {
	y, ok := m.at("daygrid")
	d := &m.day
	if !ok || d.cardW == 0 {
		return nil
	}
	col, row := (ms.X-1)/d.cardW, (ms.Y-y)/d.cardH
	i := d.first + row*d.cols + col
	if ms.Y < y || col >= d.cols || i >= len(d.items) {
		return nil
	}
	m.hit = true
	if i == d.sel && !m.selectOnly {
		return m.openOnRelease(ms, func() tea.Cmd { return m.openDayItem(i) })
	}
	d.sel = i
	return nil
}

func (m *app) dayThumbs() []string {
	var out []string
	for _, it := range m.day.items {
		out = append(out, it.thumb)
	}
	return out
}
