package main

// The command palette (: or ctrl+k): one search box over tabs, accounts,
// actions and every post, so you can type a few letters instead of finding
// the right tab and key.

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/nkapila6/postr/internal/feed"
)

type palEntry struct {
	kind, label string
	run         func() tea.Cmd
}

type palette struct {
	on      bool
	in      textinput.Model
	sel     int
	matches []palEntry
}

func (m *app) openPalette() tea.Cmd {
	in := textinput.New()
	in.Prompt = "> "
	in.Placeholder = "a post, an account, or something to do"
	in.SetWidth(50)
	m.pal = palette{on: true, in: in}
	m.filterPalette()
	return m.pal.in.Focus()
}

// keyAction runs a key on a tab, which is how most palette actions work.
func (m *app) keyAction(tab int, key string) func() tea.Cmd {
	return func() tea.Cmd {
		cmd := m.setTab(tab)
		return tea.Batch(cmd, m.press(key))
	}
}

func (m *app) palEntries() []palEntry {
	var e []palEntry
	for t, name := range tabNames {
		t := t
		e = append(e, palEntry{"tab", "Go to " + name, func() tea.Cmd { return m.setTab(t) }})
	}
	act := func(label string, tab int, key string) {
		e = append(e, palEntry{"action", label, m.keyAction(tab, key)})
	}
	act("Schedule this folder", m.tab, "S")
	act("New post", tabHome, "n")
	act("Month calendar on/off", tabHome, "c")
	act("Upload a YouTube video", tabYT, "u")
	act("Post what's due now", tabQueue, "g")
	act("Post a spec file", tabQueue, "f")
	act("Add an account", tabAccounts, "a")
	act("Back up postr to a file", tabAccounts, "b")
	act("Restore a backup", tabAccounts, "B")
	act("Turn the scheduler on", tabAccounts, "i")
	act("Turn the scheduler off", tabAccounts, "u")
	act("Scheduler log", tabAccounts, "l")
	e = append(e,
		palEntry{"action", "Refresh everything", func() tea.Cmd { return m.press("r") }},
		palEntry{"action", "Switch app sends: preview / live", func() tea.Cmd { return m.press("D") }},
		palEntry{"action", "Show or hide the key panel", func() tea.Cmd { return m.press("?") }},
		palEntry{"action", "Best times to post", func() tea.Cmd { m.bestTimesView(); return nil }},
		palEntry{"action", "Activity heatmap", func() tea.Cmd { m.heatView(); return nil }},
		palEntry{"action", "Lanes: every account by day", func() tea.Cmd { m.tab, m.scr, m.homeLanes = tabHome, scrMain, true; return nil }},
		palEntry{"action", "Edit upload.md", func() tea.Cmd { return m.editUpload() }},
		palEntry{"action", "Comments inbox: every account", func() tea.Cmd { return m.openInbox() }},
		palEntry{"action", "This week's summary", func() tea.Cmd {
			var fresh []feed.Row
			for acc, vs := range m.ytVids {
				fresh = append(fresh, feed.YouTubeRows(acc, vs)...)
			}
			for acc, ms := range m.igMedia {
				fresh = append(fresh, feed.InstagramRows(acc, ms)...)
			}
			_, m.flash = weekSummary(fresh)
			return nil
		}},
		palEntry{"action", "Fill the gaps: empty days get clips not posted yet", func() tea.Cmd { return m.gapsForm() }},
	)
	for _, t := range themeOrder {
		t := t
		e = append(e, palEntry{"theme", "Theme: " + t + " (this run; Settings, 7, keeps it)", func() tea.Cmd {
			theme = t
			m.st = newStyles(m.st.dark)
			m.flash = "theme " + t
			return nil
		}})
	}
	for _, p := range []string{"youtube", "instagram", "linkedin"} {
		for i, a := range m.platformAccounts(p) {
			p, i := p, i
			e = append(e, palEntry{"account", platformName(p) + " " + a.name + " " + a.who, func() tea.Cmd {
				m.acc[p] = i
				t := map[string]int{"youtube": tabYT, "instagram": tabIG, "linkedin": tabLI}[p]
				if p == "youtube" {
					m.setVideos()
				}
				return tea.Batch(m.setTab(t), m.loadTab(false))
			}})
		}
	}
	for _, it := range m.timeline() {
		it := it
		e = append(e, palEntry{it.platform + " " + it.state,
			fmt.Sprintf("%s  %s: %s", it.at.Local().Format("Jan 02 15:04"), it.account, oneLine(it.title, 60)),
			func() tea.Cmd { it.open(); return nil }})
	}
	return e
}

// filterPalette keeps entries containing every typed word, labels that start
// with the first word first.
func (m *app) filterPalette() {
	q := strings.Fields(strings.ToLower(m.pal.in.Value()))
	var first, rest []palEntry
	for _, e := range m.palEntries() {
		hay := strings.ToLower(e.kind + " " + e.label)
		ok := true
		for _, w := range q {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		switch {
		case !ok:
		case len(q) > 0 && strings.HasPrefix(strings.ToLower(e.label), q[0]):
			first = append(first, e)
		default:
			rest = append(rest, e)
		}
	}
	m.pal.matches = append(first, rest...)
	m.pal.sel = min(m.pal.sel, max(0, len(m.pal.matches)-1))
}

func (m *app) palKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.pal.on = false
		return nil
	case "up", "ctrl+p":
		m.pal.sel = max(0, m.pal.sel-1)
		return nil
	case "down", "ctrl+n", "tab":
		m.pal.sel = min(len(m.pal.matches)-1, m.pal.sel+1)
		return nil
	case "enter":
		return m.palRun(m.pal.sel)
	}
	var cmd tea.Cmd
	m.pal.in, cmd = m.pal.in.Update(msg)
	m.pal.sel = 0
	m.filterPalette()
	return cmd
}

func (m *app) palRun(i int) tea.Cmd {
	m.pal.on = false
	if i < 0 || i >= len(m.pal.matches) {
		return nil
	}
	m.scr = scrMain
	return m.pal.matches[i].run()
}

const palRows = 12

func (m *app) palBox() (string, int, int, int) {
	w := min(80, max(40, m.w-10))
	var b strings.Builder
	b.WriteString(m.pal.in.View() + "\n")
	b.WriteString(m.st.border.Render(strings.Repeat("─", w)) + "\n")
	start := max(0, m.pal.sel-palRows+1)
	end := min(len(m.pal.matches), start+palRows)
	if len(m.pal.matches) == 0 {
		b.WriteString(m.st.muted.Render(" nothing matches") + "\n")
	}
	for i := start; i < end; i++ {
		e := m.pal.matches[i]
		kind := m.st.muted.Render(fmt.Sprintf("%-16s", oneLine(e.kind, 16)))
		label := oneLine(e.label, w-19)
		row := " " + kind + " " + label
		if i == m.pal.sel {
			row = lipgloss.NewStyle().Background(m.st.accentC).Foreground(m.st.onAccentC).Bold(true).
				Width(w).Render(fmt.Sprintf(" %-16s %s", oneLine(e.kind, 16), label))
		}
		b.WriteString(row + "\n")
	}
	b.WriteString(m.st.muted.Render(fmt.Sprintf(" %d of %d   up/down pick  enter go  esc close", min(end, len(m.pal.matches)), len(m.pal.matches))))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(m.st.accentC).
		Background(m.st.bgC).Padding(0, 1).Width(w + 4).Render(b.String())
	return box, max(0, (m.w-lipgloss.Width(box))/2), 3, start
}

func (m *app) withPalette(screen string) string {
	if !m.pal.on {
		return screen
	}
	box, x, y, _ := m.palBox()
	return lipgloss.NewCompositor(lipgloss.NewLayer(screen), lipgloss.NewLayer(box).X(x).Y(y).Z(2)).Render()
}

// palClick runs the clicked entry; a click outside closes the palette.
func (m *app) palClick(ms tea.Mouse) tea.Cmd {
	box, x, y, start := m.palBox()
	if ms.X < x || ms.X >= x+lipgloss.Width(box) || ms.Y < y || ms.Y >= y+lipgloss.Height(box) {
		m.pal.on = false
		return nil
	}
	if i := ms.Y - y - 3; i >= 0 && start+i < len(m.pal.matches) && i < palRows {
		return m.palRun(start + i)
	}
	return nil
}
