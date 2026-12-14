package main

// Mouse: the wheel scrolls whatever has a cursor, a click picks a row (a
// second click on it opens it), and the tabs, accounts, calendar days, detail
// actions and the key panel are all clickable.
//
// Views don't know where they end up on screen, so the ones with clickable
// parts register an anchor: the text of their first line. After View builds
// the whole screen, each anchor is looked up to find its row.

import (
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

var mouseAnsiRe = regexp.MustCompile(`\x1b\[[0-9;:?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b_[^\x1b]*\x1b\\`)

func plain(s string) string { return strings.TrimLeft(mouseAnsiRe.ReplaceAllString(s, ""), " ") }

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return plain(l)
}

// anchor remembers a block's first line so View can find where it was drawn.
func (m *app) anchor(name, rendered string) {
	if m.anchors == nil {
		m.anchors = map[string]int{}
	}
	m.anchorText[name] = firstLine(rendered)
	m.anchors[name] = -1
}

// placeAnchors finds each anchor's row in the finished screen. Searching starts
// below the tab bars, which can repeat a rule line.
func (m *app) placeAnchors(screen string) {
	lines := strings.Split(screen, "\n")
	for name, text := range m.anchorText {
		if text == "" {
			continue
		}
		for i := 3; i < len(lines); i++ {
			if strings.HasPrefix(plain(lines[i]), text) {
				m.anchors[name] = i
				break
			}
		}
	}
}

func (m *app) resetAnchors() {
	m.anchors, m.anchorText = map[string]int{}, map[string]string{}
}

func (m *app) at(name string) (int, bool) {
	y, ok := m.anchors[name]
	return y, ok && y >= 0
}

func keyMsg(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	}
	r := []rune(s)
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

// press runs a key as if it was typed.
func (m *app) press(s string) tea.Cmd {
	_, cmd := m.update(keyMsg(s))
	return cmd
}

func (m *app) wheel(ms tea.Mouse) tea.Cmd {
	dir := "down"
	if ms.Button == tea.MouseWheelUp {
		dir = "up"
	}
	switch m.scr {
	case scrMain, scrTask, scrDetail:
		if m.scr == scrMain && m.tab == tabHome && m.homeCal {
			return nil // arrows move days there; scrolling a calendar by weeks is too jumpy
		}
		return m.press(dir)
	}
	return nil
}

// click handles a left click anywhere.
func (m *app) click(ms tea.Mouse) tea.Cmd {
	if ms.Button != tea.MouseLeft {
		return nil
	}
	switch m.scr {
	case scrDetail:
		return m.clickDetail(ms)
	case scrMain:
	default:
		return nil
	}
	switch ms.Y {
	case 1:
		for t, x := range m.tabX {
			if ms.X >= x[0] && ms.X < x[1] {
				return m.setTab(t)
			}
		}
		return nil
	case 2:
		p := tabPlatform(m.tab)
		for i, x := range m.subX {
			if p != "" && ms.X >= x[0] && ms.X < x[1] {
				m.acc[p], m.sel[m.tab] = i, 0
				if p == "youtube" {
					m.setVideos()
				}
				return m.loadTab(false)
			}
		}
		return nil
	}
	for _, h := range m.keyHits {
		if ms.Y == h.y && ms.X >= h.x0 && ms.X < h.x1 {
			return m.press(h.key)
		}
	}
	if m.tab == tabHome {
		if cmd, ok := m.clickHome(ms); ok {
			return cmd
		}
	}
	if m.tab == tabYT {
		return m.clickYT(ms)
	}
	// tables: rows start under the top border, header and rule
	if y, ok := m.at("rows"); ok {
		i := ms.Y - (y + 3)
		if i >= 0 && i < m.rowN {
			idx := m.rowStart + i
			if idx == m.sel[m.tab] {
				return m.press("enter")
			}
			m.sel[m.tab] = idx
		}
	}
	return nil
}

func (m *app) clickYT(ms tea.Mouse) tea.Cmd {
	y, ok := m.at("ytlist")
	if !ok {
		return nil
	}
	// the list's status bar takes two lines, then one line per video
	row := ms.Y - (y + 2)
	per := m.vlist.Paginator.PerPage
	items := m.vlist.VisibleItems()
	idx := m.vlist.Paginator.Page*per + row
	if row < 0 || row >= per || idx >= len(items) {
		return nil
	}
	if idx == m.vlist.Index() {
		return m.press("enter")
	}
	m.vlist.Select(idx)
	return nil
}

func (m *app) clickHome(ms tea.Mouse) (tea.Cmd, bool) {
	if y, ok := m.at("week"); ok && ms.Y >= y && ms.Y < y+7 && m.weekW > 0 {
		col := (ms.X - 1) / m.weekW
		if col >= 0 && col < 7 {
			m.calDay = midnight(time.Now()).AddDate(0, 0, 7*m.weekOff+col)
			m.openDay(byDay(m.timeline())[dayKey(m.calDay)])
		}
		return nil, true
	}
	if y, ok := m.at("cal"); ok && m.homeCal && m.calCW > 0 {
		row := ms.Y - (y + 2)
		col := (ms.X - 1) / m.calCW
		if row >= 0 && col >= 0 && col < 7 && row/m.calCH < m.calWeeks {
			d := m.calStart.AddDate(0, 0, (row/m.calCH)*7+col)
			if d.Equal(midnight(m.calDay)) {
				m.openDay(byDay(m.timeline())[dayKey(d)])
			} else {
				m.calDay = d
			}
		}
		return nil, true
	}
	return nil, false
}

func (m *app) clickDetail(ms tea.Mouse) tea.Cmd {
	y, ok := m.at("actions")
	if !ok {
		return nil
	}
	i := ms.Y - (y + 1) // under the box's top border
	if i < 0 || i >= len(m.det.actions) || ms.X > 36 {
		return nil
	}
	if i == m.dsel {
		return m.press("enter")
	}
	m.dsel = i
	return nil
}

type keyHit struct {
	y, x0, x1 int
	key       string
}

// clickable says whether a which-key entry is a single key a click can send.
func clickable(k string) bool {
	switch k {
	case "enter", "tab", "shift+tab", "esc":
		return true
	}
	return len([]rune(k)) == 1
}
