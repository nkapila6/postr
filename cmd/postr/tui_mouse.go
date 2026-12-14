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
	"charm.land/lipgloss/v2"
	"github.com/nkapila6/postr/internal/queue"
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
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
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
	m.pending, m.drag = nil, nil
	if m.scr == scrMain && m.tab == tabHome && !m.selectOnly {
		if it := m.itemAt(ms); it != nil {
			m.drag = &dragState{item: *it, x: ms.X, y: ms.Y}
		}
	}
	switch m.scr {
	case scrDetail:
		return m.clickDetail(ms)
	case scrDay:
		return m.clickDay(ms)
	case scrInbox:
		return m.clickInbox(ms)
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
			m.hit = true
			if idx == m.sel[m.tab] && !m.selectOnly {
				return m.openOnRelease(ms, func() tea.Cmd { return m.press("enter") })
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
	m.hit = true
	if idx == m.vlist.Index() && !m.selectOnly {
		return m.openOnRelease(ms, func() tea.Cmd { return m.press("enter") })
	}
	m.vlist.Select(idx)
	return nil
}

func (m *app) clickHome(ms tea.Mouse) (tea.Cmd, bool) {
	if m.homeLanes {
		return m.clickLanes(ms), true
	}
	if y, ok := m.at("week"); ok && ms.Y >= y && ms.Y < y+7 && m.weekW > 0 {
		col := (ms.X - 1) / m.weekW
		if col >= 0 && col < 7 {
			m.hit = true
			m.calDay = midnight(time.Now()).AddDate(0, 0, 7*m.weekOff+col)
			day := m.calDay
			m.openOnRelease(ms, func() tea.Cmd { m.openDay(byDay(m.timeline())[dayKey(day)]); return nil })
		}
		return nil, true
	}
	if y, ok := m.at("cal"); ok && m.homeCal && m.calCW > 0 {
		row := ms.Y - (y + 2)
		col := (ms.X - 1) / m.calCW
		if row >= 0 && col >= 0 && col < 7 && row/m.calCH < m.calWeeks {
			d := m.calStart.AddDate(0, 0, (row/m.calCH)*7+col)
			m.hit = true
			if d.Equal(midnight(m.calDay)) && !m.selectOnly {
				m.openOnRelease(ms, func() tea.Cmd { m.openDay(byDay(m.timeline())[dayKey(d)]); return nil })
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
		return m.openOnRelease(ms, func() tea.Cmd { return m.press("enter") })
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
	case "enter", "tab", "shift+tab", "esc", "space":
		return true
	}
	return len([]rune(k)) == 1
}

// --- right click ---

// menuState is the right-click menu: the actions of whatever was under the
// pointer, shown where it was clicked, over the current screen.
type menuState struct {
	on   bool
	x, y int
	sel  int
}

// contextMenu selects what's under the pointer, opens it the way enter
// would, and if that gives a detail screen, shows its actions as a menu.
func (m *app) contextMenu(ms tea.Mouse) tea.Cmd {
	if m.scr != scrMain || ms.Y <= 2 {
		return nil
	}
	m.hit, m.selectOnly = false, true
	cmd := m.click(tea.Mouse{X: ms.X, Y: ms.Y, Button: tea.MouseLeft})
	m.selectOnly = false
	if m.pending != nil {
		cmd = tea.Batch(cmd, m.pending())
		m.pending = nil
	} else if m.scr == scrMain {
		if !m.hit {
			return cmd
		}
		cmd = tea.Batch(cmd, m.press("enter"))
	}
	if m.scr != scrDetail {
		return cmd // enter went to a form or a task, which is fine too
	}
	m.scr = scrMain
	m.menu = menuState{on: true, x: ms.X, y: ms.Y}
	return cmd
}

func (m *app) menuItems() []string {
	out := make([]string, len(m.det.actions))
	for i, a := range m.det.actions {
		if a == "Back" {
			a = "Close"
		}
		out[i] = a
	}
	return out
}

func (m *app) menuRun(i int) tea.Cmd {
	m.menu.on = false
	acts := m.det.actions
	if i < 0 || i >= len(acts) || acts[i] == "Back" || m.det.do == nil {
		return nil
	}
	m.scr, m.dsel = scrDetail, i
	return m.det.do(acts[i])
}

func (m *app) menuKey(k string) tea.Cmd {
	n := len(m.det.actions)
	switch k {
	case "up", "k":
		m.menu.sel = (m.menu.sel - 1 + n) % n
	case "down", "j":
		m.menu.sel = (m.menu.sel + 1) % n
	case "enter":
		return m.menuRun(m.menu.sel)
	case "esc", "q":
		m.menu.on = false
	}
	return nil
}

// menuBox draws the menu and says where it goes, kept on screen.
func (m *app) menuBox() (string, int, int) {
	items := m.menuItems()
	w := lipgloss.Width(oneLine(m.det.title, 30))
	for _, a := range items {
		w = max(w, lipgloss.Width(a)+2)
	}
	var b strings.Builder
	b.WriteString(m.st.muted.Render(oneLine(m.det.title, 30)) + "\n")
	for i, a := range items {
		row := lipgloss.NewStyle().Width(w).Render(" " + a)
		if i == m.menu.sel {
			row = lipgloss.NewStyle().Background(m.st.accentC).Foreground(m.st.onAccentC).Bold(true).Width(w).Render(" " + a)
		}
		b.WriteString(row + "\n")
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(m.st.accentC).
		Background(m.st.bgC).Padding(0, 1).Render(strings.TrimRight(b.String(), "\n"))
	x := min(m.menu.x, max(0, m.w-lipgloss.Width(box)))
	y := min(m.menu.y, max(0, m.h-lipgloss.Height(box)))
	return box, x, y
}

func (m *app) withMenu(screen string) string {
	if !m.menu.on {
		return screen
	}
	box, x, y := m.menuBox()
	return lipgloss.NewCompositor(lipgloss.NewLayer(screen), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
}

// menuClick runs the action clicked on; a click anywhere else closes the menu.
func (m *app) menuClick(ms tea.Mouse) tea.Cmd {
	box, x, y := m.menuBox()
	i := ms.Y - y - 2 // border, then the title line
	inside := ms.X >= x && ms.X < x+lipgloss.Width(box) && ms.Y >= y && ms.Y < y+lipgloss.Height(box)
	if inside && ms.Button == tea.MouseLeft && i >= 0 && i < len(m.det.actions) {
		return m.menuRun(i)
	}
	if inside {
		return nil
	}
	m.menu.on = false
	if ms.Button == tea.MouseRight {
		return m.contextMenu(ms)
	}
	return nil
}

// --- open on release, drag to reschedule ---

type dragState struct {
	item   tlItem
	x, y   int
	moving bool
}

// openOnRelease holds an open until the button comes up, so pressing on a
// selected post can still turn into a drag.
func (m *app) openOnRelease(ms tea.Mouse, f func() tea.Cmd) tea.Cmd {
	m.pending, m.pressX, m.pressY = f, ms.X, ms.Y
	return nil
}

func (m *app) dragMove(ms tea.Mouse) {
	d := m.drag
	if d == nil || (ms.X == d.x && ms.Y == d.y) {
		return
	}
	d.moving = true
	m.pending = nil
	if day, ok := m.dayAt(ms); ok {
		m.flash = "drop to move " + oneLine(d.item.title, 30) + " to " + day.Format("Mon Jan 02") + d.item.at.Local().Format(" 15:04")
	} else {
		m.flash = "drag onto a day to move " + oneLine(d.item.title, 30)
	}
}

func (m *app) release(ms tea.Mouse) tea.Cmd {
	d, open := m.drag, m.pending
	m.drag, m.pending = nil, nil
	if d != nil && d.moving {
		day, ok := m.dayAt(ms)
		if !ok {
			m.flash = ""
			return nil
		}
		return m.dropOn(d.item, day)
	}
	if open != nil && ms.X == m.pressX && ms.Y == m.pressY {
		return open()
	}
	return nil
}

// dropOn moves a queued post to another day at the same time of day.
func (m *app) dropOn(it tlItem, day time.Time) tea.Cmd {
	if it.job == nil {
		m.flash = "only posts waiting in postr's queue can be dragged"
		return nil
	}
	old := it.job.At.Local()
	at := time.Date(day.Year(), day.Month(), day.Day(), old.Hour(), old.Minute(), 0, 0, time.Local)
	if dayKey(at) == dayKey(old) {
		m.flash = ""
		return nil
	}
	if at.Before(time.Now()) {
		m.flash = "that time has passed; pick a later day"
		return nil
	}
	m.calDay = midnight(at)
	return m.queueEdit("moved "+oneLine(it.title, 30)+" from "+old.Format("Mon Jan 02")+" to "+at.Format("Mon Jan 02 15:04"),
		func(s *queue.Store) error {
			return s.Edit(it.job.ID, func(j *queue.Job) error {
				j.At, j.NextTry = at, time.Time{}
				return nil
			})
		})
}

// dayAt is the day under the pointer in the week strip or month calendar.
func (m *app) dayAt(ms tea.Mouse) (time.Time, bool) {
	if y, ok := m.at("week"); ok && !m.homeCal && ms.Y >= y && ms.Y < y+7 && m.weekW > 0 {
		if col := (ms.X - 1) / m.weekW; col >= 0 && col < 7 {
			return midnight(time.Now()).AddDate(0, 0, 7*m.weekOff+col), true
		}
	}
	if y, ok := m.at("cal"); ok && m.homeCal && m.calCW > 0 {
		row, col := ms.Y-(y+2), (ms.X-1)/m.calCW
		if row >= 0 && col >= 0 && col < 7 && row/m.calCH < m.calWeeks {
			return m.calStart.AddDate(0, 0, (row/m.calCH)*7+col), true
		}
	}
	return time.Time{}, false
}

// itemAt is the post under the pointer on Home: a list row, a line in a
// week box, or a title in a calendar day.
func (m *app) itemAt(ms tea.Mouse) *tlItem {
	items := m.timeline()
	if y, ok := m.at("rows"); ok && !m.homeCal {
		if i := ms.Y - (y + 3); i >= 0 && i < m.rowN && m.rowStart+i < len(items) {
			return &items[m.rowStart+i]
		}
	}
	day, ok := m.dayAt(ms)
	if !ok {
		return nil
	}
	its := byDay(items)[dayKey(day)]
	var idx int
	if m.homeCal {
		y, _ := m.at("cal")
		idx = (ms.Y-(y+2))%m.calCH - 2 // day number, dots, then titles
	} else {
		y, _ := m.at("week")
		idx = (ms.Y - y - 2) / max(1, m.weekPer) // border, day name, then posts
		if ms.Y-y-2 < 0 {
			idx = -1
		}
	}
	if idx < 0 || idx >= len(its) {
		return nil
	}
	return &its[idx]
}
