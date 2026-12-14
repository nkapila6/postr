package main

import (
	"image/color"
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
	section                      lipgloss.Style
	selected, panel, flash, warn lipgloss.Style
	ok, bad, box, card           lipgloss.Style
	border, headerCell           lipgloss.Style
	huh                          huh.Theme

	accentC, mutedC, lineC, bgC color.Color
	okC, warnC, badC            color.Color
	ytC, igC, liC               color.Color
}

func newStyles(dark bool) styles {
	ld := lipgloss.LightDark(dark)
	accent := ld(lipgloss.Color("#6D28D9"), lipgloss.Color("#A78BFA"))
	muted := ld(lipgloss.Color("#6B7280"), lipgloss.Color("#8B949E"))
	line := ld(lipgloss.Color("#D0D7DE"), lipgloss.Color("#30363D"))
	fg := ld(lipgloss.Color("#1F2328"), lipgloss.Color("#E6EDF3"))
	okC := ld(lipgloss.Color("#1A7F37"), lipgloss.Color("#3FB950"))
	warnC := ld(lipgloss.Color("#9A6700"), lipgloss.Color("#D29922"))
	badC := ld(lipgloss.Color("#CF222E"), lipgloss.Color("#F85149"))
	return styles{
		accentC: accent, mutedC: muted, lineC: line,
		bgC: ld(lipgloss.Color("#FFFFFF"), lipgloss.Color("#0D1117")),
		okC: okC, warnC: warnC, badC: badC,
		ytC:        ld(lipgloss.Color("#CC0000"), lipgloss.Color("#FF4E45")),
		igC:        ld(lipgloss.Color("#C13584"), lipgloss.Color("#F56EB3")),
		liC:        ld(lipgloss.Color("#0A66C2"), lipgloss.Color("#4C9AFF")),
		dark:       dark,
		title:      lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(accent).Padding(0, 1),
		h1:         lipgloss.NewStyle().Bold(true).Foreground(fg),
		section:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		muted:      lipgloss.NewStyle().Foreground(muted),
		accent:     lipgloss.NewStyle().Foreground(accent),
		selected:   lipgloss.NewStyle().Foreground(accent).Bold(true),
		panel:      lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 1),
		card:       lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 2),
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

// tableOpts colours cells and marks a selected row (-1 for none).
type tableOpts struct {
	sel   int
	color func(row, col int) color.Color
}

// table renders rows with a light rounded border and muted headers. Too-wide
// tables get their widest column cut down by hand: lipgloss's own Width() shrink
// misdraws the borders when cells have padding.
func (m *app) table(headers []string, rows [][]string, width int, opts ...tableOpts) string {
	o := tableOpts{sel: -1}
	if len(opts) > 0 {
		o = opts[0]
	}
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
			st := lipgloss.NewStyle().Padding(0, 1)
			if o.color != nil {
				if c := o.color(row, col); c != nil {
					st = st.Foreground(c)
				}
			}
			if row == o.sel {
				st = st.Bold(true).Background(m.st.lineC)
			}
			return st
		}).Render()
}

// platformColor is the brand-ish colour for a platform name in any spelling.
func (st *styles) platformColor(p string) color.Color {
	switch strings.ToLower(p) {
	case "youtube", "yt":
		return st.ytC
	case "instagram", "ig":
		return st.igC
	case "linkedin", "li":
		return st.liC
	}
	return nil
}

// pill is a small solid label, e.g. a status.
func (st *styles) pill(text string, bg color.Color) string {
	return lipgloss.NewStyle().Foreground(st.bgC).Background(bg).Bold(true).Padding(0, 1).Render(text)
}

// dot is a coloured bullet for a platform.
func (st *styles) dot(p string) string {
	c := st.platformColor(p)
	if c == nil {
		return st.muted.Render("·")
	}
	return lipgloss.NewStyle().Foreground(c).Render("●")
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
