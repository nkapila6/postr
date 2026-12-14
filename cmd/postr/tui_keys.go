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
		return []kb{{"enter", "open job"}, {"x", "cancel job"}, {"t", "retry job"},
			{"g", "post what's due now"}, {"f", "post a spec file"}}
	case tabAccounts:
		return []kb{{"a", "add account"}, {"enter", "log in again"}, {"i", "scheduler on"},
			{"u", "scheduler off"}, {"g", "post what's due now"}, {"l", "scheduler log"},
			{"b", "back up to a file"}, {"B", "restore a backup"}}
	}
	if m.homeCal {
		return []kb{{"arrows", "move day"}, {"< >", "month"}, {"t", "today"}, {"enter", "open the day"},
			{"c", "back to the list"}, {"n", "new post"}}
	}
	return []kb{{"enter", "open item"}, {"s", "schedule this folder"}, {"n", "new post"}, {"c", "month calendar"},
		{"< >", "week"}, {"t", "this week"}}
}

func (m *app) navKeys() []kb {
	k := []kb{{"1-6", "go to tab"}, {"tab", "next tab"}, {"shift+tab", "previous tab"}}
	if p := tabPlatform(m.tab); p != "" && len(m.platformAccounts(p)) > 1 {
		k = append(k, kb{"[ ]", "switch account"})
	}
	mode := kb{"D", "go live (DRY RUN is on)"}
	if !m.dry {
		mode = kb{"D", "back to dry run"}
	}
	return append(k, kb{"S", "schedule this folder"}, mode, kb{"j/k", "down / up"}, kb{"r", "refresh"}, kb{"?", "hide keys"}, kb{"q", "quit"})
}

// whichKeyHeight is how many rows the panel takes, so the body can shrink to fit.
func (m *app) whichKeyHeight(w int) int {
	if !m.showKeys || m.scr != scrMain {
		return 0
	}
	return len(m.keyRows(m.tabKeys(), w)) + len(m.keyRows(m.navKeys(), w)) + 1
}

// keyRows lays entries out in as many columns as fit.
func (m *app) keyRows(ks []kb, w int) []string {
	cell := 0
	for _, k := range ks {
		cell = max(cell, lipgloss.Width(k.key)+lipgloss.Width(k.desc)+5)
	}
	cols := max(1, (w-4)/max(1, cell))
	var rows []string
	for i := 0; i < len(ks); i += cols {
		var b strings.Builder
		for _, k := range ks[i:min(i+cols, len(ks))] {
			s := m.st.section.Render(k.key) + "  " + k.desc
			b.WriteString(s + strings.Repeat(" ", max(1, cell-lipgloss.Width(s))))
		}
		rows = append(rows, strings.TrimRight(b.String(), " "))
	}
	return rows
}

func (m *app) whichKey(w int) string {
	var b strings.Builder
	b.WriteString(m.st.border.Render(strings.Repeat("─", max(0, w))) + "\n")
	for _, r := range m.keyRows(m.tabKeys(), w) {
		b.WriteString(" " + r + "\n")
	}
	for _, r := range m.keyRows(m.navKeys(), w) {
		b.WriteString(" " + r + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
