package main

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// kb is one entry in the which-key panel.
type kb struct{ key, desc string }

// tabKeys lists what the current tab's keys do. The footer and the which-key
// panel both read from here so they can't drift apart.
func (m *app) tabKeys() []kb {
	switch m.tab {
	case tabYT:
		return []kb{{"enter", "open video"}, {"/", "filter"}, {"v", "all / scheduled / shorts"},
			{"u", "upload"}, {"s", "stats"}, {"p", "playlists"}}
	case tabIG:
		return []kb{{"enter", "open post"}, {"n", "new post"}}
	case tabLI:
		return []kb{{"enter", "open post"}, {"n", "new post"}, {"d", "delete post"}, {"o", "pages you admin"}}
	case tabQueue:
		return []kb{{"enter", "open post"}, {"space", "mark"}, {"*", "mark the account's posts"}, {"U", "clear marks"},
			{"m", "move marked"}, {"x", "cancel marked"}, {"c", "change time"}, {"e", "draft / back on schedule"}, {"a", "filter account"}, {"s", "filter state"}, {"t", "retry, or post a held one"}, {"p", "post again"},
			{"P", "pause/resume account"}, {"A", "line up with other platform"}, {"ctrl+z", "undo"}, {"g", "post what's due now"}, {"f", "post a spec file"}}
	case tabAccounts:
		return []kb{{"a", "add account"}, {"enter", "log in again"}, {"i", "scheduler on"},
			{"u", "scheduler off"}, {"g", "post what's due now"}, {"l", "scheduler log"},
			{"p", "pause/resume account"}, {"b", "back up to a file"}, {"B", "restore a backup"}}
	case tabSettings:
		return []kb{{"enter", "next choice"}, {"left", "previous choice"}, {"r", "back to default"}}
	}
	if m.homeLanes {
		return []kb{{"arrows", "move"}, {"< >", "week"}, {"t", "today"}, {"enter", "open"}, {"L", "back"}, {"c", "month calendar"}}
	}
	if m.homeCal {
		return []kb{{"arrows", "move day"}, {"< >", "month"}, {"t", "today"}, {"enter", "open the day"},
			{"c", "back to the list"}, {"n", "new post"}}
	}
	return []kb{{"enter", "open item"}, {"s", "schedule this folder"}, {"e", "edit upload.md"}, {"F", "fill empty days"}, {"C", "comments inbox"}, {"n", "new post"}, {"c", "month calendar"}, {"L", "lanes"}, {"H", "activity heatmap"}, {"v", "stats page or post list"}, {"B", "best times"},
		{"< >", "week"}, {"t", "this week"}}
}

func (m *app) navKeys() []kb {
	k := []kb{{"1-7", "go to tab"}, {"tab", "next tab"}, {"shift+tab", "previous tab"}}
	if p := tabPlatform(m.tab); p != "" && len(m.platformAccounts(p)) > 1 {
		k = append(k, kb{"[ ]", "switch account"})
	}
	mode := kb{"D", "app sends live (preview now)"}
	if !m.dry {
		mode = kb{"D", "app back to preview"}
	}
	return append(k, kb{":", "search everything"}, kb{"w", "open the post in the browser"}, kb{"S", "schedule this folder"}, mode, kb{"j/k", "down / up"}, kb{"r", "refresh"}, kb{"?", "hide keys"}, kb{"q", "quit"})
}

// whichKeyHeight is how many rows the panel takes, so the body can shrink to fit.
func (m *app) whichKeyHeight(w int) int {
	if !m.showKeys || m.scr != scrMain {
		return 0
	}
	return len(m.keyRows(m.tabKeys(), w, nil, 0)) + len(m.keyRows(m.navKeys(), w, nil, 0)) + 1
}

// keyRows lays entries out in as many columns as fit. With hits, it also
// records where each single-key entry sits, y0 being its first row on screen.
func (m *app) keyRows(ks []kb, w int, hits *[]keyHit, y0 int) []string {
	cell := 0
	for _, k := range ks {
		cell = max(cell, lipgloss.Width(k.key)+lipgloss.Width(k.desc)+5)
	}
	cols := max(1, (w-4)/max(1, cell))
	var rows []string
	for i := 0; i < len(ks); i += cols {
		var b strings.Builder
		x := 1 // the panel's left margin
		for _, k := range ks[i:min(i+cols, len(ks))] {
			s := m.st.section.Render(k.key) + "  " + k.desc
			if hits != nil && clickable(k.key) {
				*hits = append(*hits, keyHit{y: y0 + len(rows), x0: x, x1: x + lipgloss.Width(s), key: k.key})
			}
			x += max(lipgloss.Width(s)+1, cell)
			b.WriteString(s + strings.Repeat(" ", max(1, cell-lipgloss.Width(s))))
		}
		rows = append(rows, strings.TrimRight(b.String(), " "))
	}
	return rows
}

// whichKey draws the panel; y0 is the screen row of its top rule.
func (m *app) whichKey(w, y0 int) string {
	var b strings.Builder
	b.WriteString(m.st.border.Render(strings.Repeat("─", max(0, w))) + "\n")
	top := m.keyRows(m.tabKeys(), w, &m.keyHits, y0+1)
	for _, r := range top {
		b.WriteString(" " + r + "\n")
	}
	for _, r := range m.keyRows(m.navKeys(), w, &m.keyHits, y0+1+len(top)) {
		b.WriteString(" " + r + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
