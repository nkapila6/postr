package main

import (
	"regexp"
	"strings"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"

	"github.com/nkapila6/postr/internal/queue"
)

// styles keeps the app neutral, like the icon: greys, one violet accent,
// and green/amber/red only where they mean something.
type styles struct {
	dark                         bool
	title, h1, muted, accent     lipgloss.Style
	selected, panel, flash, warn lipgloss.Style
	ok, bad, box                 lipgloss.Style
	border, headerCell           lipgloss.Style
	huh                          huh.Theme
}

func newStyles(dark bool) styles {
	ld := lipgloss.LightDark(dark)
	accent := ld(lipgloss.Color("#6D28D9"), lipgloss.Color("#A78BFA"))
	muted := ld(lipgloss.Color("#6B7280"), lipgloss.Color("#8B949E"))
	line := ld(lipgloss.Color("#D0D7DE"), lipgloss.Color("#30363D"))
	fg := ld(lipgloss.Color("#1F2328"), lipgloss.Color("#E6EDF3"))
	return styles{
		dark:       dark,
		title:      lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#F6F8FA")).Background(lipgloss.Color("#24292F")),
		h1:         lipgloss.NewStyle().Bold(true).Foreground(fg),
		muted:      lipgloss.NewStyle().Foreground(muted),
		accent:     lipgloss.NewStyle().Foreground(accent),
		selected:   lipgloss.NewStyle().Foreground(accent).Bold(true),
		panel:      lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 1),
		box:        lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 1),
		flash:      lipgloss.NewStyle().Foreground(accent).Bold(true),
		warn:       lipgloss.NewStyle().Foreground(ld(lipgloss.Color("#9A6700"), lipgloss.Color("#D29922"))),
		ok:         lipgloss.NewStyle().Foreground(ld(lipgloss.Color("#1A7F37"), lipgloss.Color("#3FB950"))).Bold(true),
		bad:        lipgloss.NewStyle().Foreground(ld(lipgloss.Color("#CF222E"), lipgloss.Color("#F85149"))).Bold(true),
		border:     lipgloss.NewStyle().Foreground(line),
		headerCell: lipgloss.NewStyle().Foreground(muted).Bold(true).Padding(0, 1),
		huh:        huh.ThemeFunc(postrTheme),
	}
}

// table renders rows with a light rounded border and muted headers. Too-wide
// tables get their widest column cut down by hand: lipgloss's own Width() shrink
// misdraws the borders when cells have padding.
func (m *app) table(headers []string, rows [][]string, width int) string {
	widths := make([]int, len(headers))
	for c, h := range headers {
		widths[c] = lipgloss.Width(h)
	}
	for _, r := range rows {
		for c, cell := range r {
			if c < len(widths) {
				widths[c] = max(widths[c], lipgloss.Width(cell))
			}
		}
	}
	total := len(widths) + 1
	for _, w := range widths {
		total += w + 2
	}
	if over := total - (width - 2); over > 0 {
		wide := 0
		for c := range widths {
			if widths[c] > widths[wide] {
				wide = c
			}
		}
		limit := max(8, widths[wide]-over)
		cut := make([][]string, len(rows))
		for i, r := range rows {
			cut[i] = append([]string(nil), r...)
			if rs := []rune(cut[i][wide]); len(rs) > limit {
				cut[i][wide] = string(rs[:limit-3]) + "..."
			}
		}
		rows = cut
	}
	return table.New().
		Border(lipgloss.RoundedBorder()).
		BorderStyle(m.st.border).
		Headers(headers...).
		Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return m.st.headerCell
			}
			return lipgloss.NewStyle().Padding(0, 1)
		}).Render()
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

// jobLabel is a one-line description of a queued post.
func jobLabel(j *queue.Job) string {
	s := j.Spec
	var who, text, media string
	switch {
	case s.Instagram != nil:
		who, text, media = s.Instagram.Account, s.Instagram.Caption, s.Instagram.Media
	case s.LinkedIn != nil:
		who, text, media = or(s.LinkedIn.Account, s.LinkedIn.As), s.LinkedIn.Text, s.LinkedIn.Media
	case s.YouTube != nil:
		who, text, media = s.YouTube.Account, s.YouTube.Title, s.YouTube.Media
	}
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if first == "" && media != "" {
		first = media[strings.LastIndex(media, "/")+1:]
	}
	if len([]rune(first)) > 48 {
		first = string([]rune(first)[:47]) + "..."
	}
	return who + ": " + first
}

// postrTheme is huh's base theme with the app's violet accent instead of Charm's pink.
func postrTheme(dark bool) *huh.Styles {
	t := huh.ThemeBase(dark)
	ld := lipgloss.LightDark(dark)
	accent := ld(lipgloss.Color("#6D28D9"), lipgloss.Color("#A78BFA"))
	muted := ld(lipgloss.Color("#6B7280"), lipgloss.Color("#8B949E"))
	line := ld(lipgloss.Color("#D0D7DE"), lipgloss.Color("#30363D"))
	f := &t.Focused
	f.Base = f.Base.BorderForeground(accent)
	f.Title = f.Title.Foreground(accent).Bold(true)
	f.NoteTitle = f.NoteTitle.Foreground(accent).Bold(true)
	f.Description = f.Description.Foreground(muted)
	f.SelectSelector = f.SelectSelector.Foreground(accent)
	f.MultiSelectSelector = f.MultiSelectSelector.Foreground(accent)
	f.SelectedOption = f.SelectedOption.Foreground(accent)
	f.SelectedPrefix = f.SelectedPrefix.Foreground(accent)
	f.NextIndicator = f.NextIndicator.Foreground(accent)
	f.PrevIndicator = f.PrevIndicator.Foreground(accent)
	f.FocusedButton = f.FocusedButton.Foreground(lipgloss.Color("#FFFFFF")).Background(accent)
	f.TextInput.Cursor = f.TextInput.Cursor.Foreground(accent)
	f.TextInput.Prompt = f.TextInput.Prompt.Foreground(accent)
	t.Blurred = t.Focused
	t.Blurred.Base = t.Blurred.Base.BorderForeground(line)
	t.Blurred.Title = t.Blurred.Title.Foreground(muted).Bold(false)
	return t
}
