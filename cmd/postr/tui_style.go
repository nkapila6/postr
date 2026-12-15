package main

import (
	"image/color"
	"os"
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
	okC, warnC, badC, onAccentC color.Color
	fgC                         color.Color
	ytC, igC, liC               color.Color
	acctC                       []color.Color // one per account, in m.home.accounts order
}

// themePalette is one theme: each colour as {light, dark}.
type themePalette struct {
	accent, muted, line, fg, bg, ok, warn, bad, yt, ig, li, onAccent [2]string
	// accounts tells accounts apart in charts and tiles. No reds: red means
	// something broke.
	accounts [][2]string
}

var themes = map[string]themePalette{
	"default": {
		accent: [2]string{"#6D28D9", "#A78BFA"}, muted: [2]string{"#6B7280", "#8B949E"}, line: [2]string{"#D0D7DE", "#30363D"},
		fg: [2]string{"#1F2328", "#E6EDF3"}, bg: [2]string{"#FFFFFF", "#0D1117"},
		ok: [2]string{"#1A7F37", "#3FB950"}, warn: [2]string{"#9A6700", "#D29922"}, bad: [2]string{"#CF222E", "#F85149"},
		yt: [2]string{"#CC0000", "#FF4E45"}, ig: [2]string{"#C13584", "#F56EB3"}, li: [2]string{"#0A66C2", "#4C9AFF"},
		onAccent: [2]string{"#FFFFFF", "#FFFFFF"},
		accounts: [][2]string{{"#6D28D9", "#A78BFA"}, {"#0F766E", "#39C5BB"}, {"#9A6700", "#E3B341"}, {"#0969DA", "#79C0FF"},
			{"#BF3989", "#F778BA"}, {"#BC4C00", "#FFA657"}, {"#1A7F37", "#56D364"}, {"#8250DF", "#D2A8FF"}},
	},
	// Latte for light terminals, Mocha for dark
	"catppuccin": {
		accent: [2]string{"#8839EF", "#CBA6F7"}, muted: [2]string{"#6C6F85", "#A6ADC8"}, line: [2]string{"#CCD0DA", "#45475A"},
		fg: [2]string{"#4C4F69", "#CDD6F4"}, bg: [2]string{"#EFF1F5", "#1E1E2E"},
		ok: [2]string{"#40A02B", "#A6E3A1"}, warn: [2]string{"#DF8E1D", "#F9E2AF"}, bad: [2]string{"#D20F39", "#F38BA8"},
		yt: [2]string{"#E64553", "#EBA0AC"}, ig: [2]string{"#EA76CB", "#F5C2E7"}, li: [2]string{"#1E66F5", "#89B4FA"},
		onAccent: [2]string{"#EFF1F5", "#1E1E2E"},
		accounts: [][2]string{{"#8839EF", "#CBA6F7"}, {"#179299", "#94E2D5"}, {"#DF8E1D", "#F9E2AF"}, {"#1E66F5", "#89B4FA"},
			{"#EA76CB", "#F5C2E7"}, {"#FE640B", "#FAB387"}, {"#209FB5", "#74C7EC"}, {"#40A02B", "#A6E3A1"}},
	},
	"gruvbox": {
		accent: [2]string{"#AF3A03", "#FE8019"}, muted: [2]string{"#7C6F64", "#A89984"}, line: [2]string{"#D5C4A1", "#504945"},
		fg: [2]string{"#3C3836", "#EBDBB2"}, bg: [2]string{"#FBF1C7", "#282828"},
		ok: [2]string{"#79740E", "#B8BB26"}, warn: [2]string{"#B57614", "#FABD2F"}, bad: [2]string{"#9D0006", "#FB4934"},
		yt: [2]string{"#CC241D", "#FB4934"}, ig: [2]string{"#B16286", "#D3869B"}, li: [2]string{"#076678", "#83A598"},
		onAccent: [2]string{"#FBF1C7", "#282828"},
		accounts: [][2]string{{"#8F3F71", "#D3869B"}, {"#427B58", "#8EC07C"}, {"#B57614", "#FABD2F"}, {"#076678", "#83A598"},
			{"#AF3A03", "#FE8019"}, {"#79740E", "#B8BB26"}, {"#7C6F64", "#D5C4A1"}},
	},
	"nord": {
		accent: [2]string{"#5E81AC", "#88C0D0"}, muted: [2]string{"#4C566A", "#7B88A1"}, line: [2]string{"#D8DEE9", "#3B4252"},
		fg: [2]string{"#2E3440", "#ECEFF4"}, bg: [2]string{"#ECEFF4", "#2E3440"},
		ok: [2]string{"#5B7A3E", "#A3BE8C"}, warn: [2]string{"#B5872E", "#EBCB8B"}, bad: [2]string{"#BF616A", "#BF616A"},
		yt: [2]string{"#BF616A", "#D08770"}, ig: [2]string{"#B48EAD", "#B48EAD"}, li: [2]string{"#5E81AC", "#81A1C1"},
		onAccent: [2]string{"#ECEFF4", "#2E3440"},
		accounts: [][2]string{{"#5E81AC", "#88C0D0"}, {"#B48EAD", "#B48EAD"}, {"#B5872E", "#EBCB8B"}, {"#3E8A86", "#8FBCBB"},
			{"#C0704F", "#D08770"}, {"#5B7A3E", "#A3BE8C"}, {"#2E5A88", "#81A1C1"}},
	},
	// greys, with colour only where it means something
	"mono": {
		accent: [2]string{"#111111", "#EEEEEE"}, muted: [2]string{"#777777", "#888888"}, line: [2]string{"#CCCCCC", "#333333"},
		fg: [2]string{"#111111", "#EEEEEE"}, bg: [2]string{"#FFFFFF", "#000000"},
		ok: [2]string{"#1A7F37", "#3FB950"}, warn: [2]string{"#9A6700", "#D29922"}, bad: [2]string{"#CF222E", "#F85149"},
		yt: [2]string{"#555555", "#BBBBBB"}, ig: [2]string{"#555555", "#BBBBBB"}, li: [2]string{"#555555", "#BBBBBB"},
		onAccent: [2]string{"#FFFFFF", "#000000"},
		accounts: [][2]string{{"#111111", "#EEEEEE"}, {"#555555", "#AAAAAA"}, {"#888888", "#777777"}, {"#333333", "#CCCCCC"},
			{"#666666", "#999999"}},
	},
	// the docs site and nkapila.me: slate blue, sage, warm paper
	"nkapila": {
		accent: [2]string{"#284B63", "#7B97AA"}, muted: [2]string{"#6E6E6E", "#9A9A9E"}, line: [2]string{"#E2E0E0", "#302E30"},
		fg: [2]string{"#2B2B2B", "#EBEBEC"}, bg: [2]string{"#FAF8F8", "#161618"},
		ok: [2]string{"#4F7A6F", "#84A59D"}, warn: [2]string{"#A0782C", "#D9B26F"}, bad: [2]string{"#B5483D", "#E07A6F"},
		yt: [2]string{"#B5483D", "#E07A6F"}, ig: [2]string{"#8E4E73", "#C995B4"}, li: [2]string{"#3D6E8F", "#8FB3C9"},
		onAccent: [2]string{"#FAF8F8", "#161618"},
		accounts: [][2]string{{"#284B63", "#7B97AA"}, {"#5E8478", "#84A59D"}, {"#A0782C", "#D9B26F"}, {"#7D5A7D", "#B58DB5"},
			{"#9A6A4A", "#C99A7A"}, {"#4C7A99", "#9FB7C9"}, {"#6B6B3A", "#B5B58A"}},
	},
}

var themeOrder = []string{"default", "catppuccin", "gruvbox", "nord", "mono", "nkapila"}

// theme is picked with POSTR_THEME, or from the command palette for this run.
var theme = func() string {
	if t := os.Getenv("POSTR_THEME"); themes[t].accent[0] != "" {
		return t
	}
	return "default"
}()

func newStyles(dark bool) styles {
	ld := lipgloss.LightDark(dark)
	p := themes[theme]
	c := func(v [2]string) color.Color { return ld(lipgloss.Color(v[0]), lipgloss.Color(v[1])) }
	accent, muted, line, fg := c(p.accent), c(p.muted), c(p.line), c(p.fg)
	okC, warnC, badC := c(p.ok), c(p.warn), c(p.bad)
	onAccent := c(p.onAccent)
	var accts []color.Color
	for _, a := range p.accounts {
		accts = append(accts, c(a))
	}
	return styles{
		acctC:   accts,
		accentC: accent, mutedC: muted, lineC: line,
		bgC: c(p.bg), onAccentC: onAccent, fgC: fg,
		okC: okC, warnC: warnC, badC: badC,
		ytC:        c(p.yt),
		igC:        c(p.ig),
		liC:        c(p.li),
		dark:       dark,
		title:      lipgloss.NewStyle().Bold(true).Foreground(onAccent).Background(accent).Padding(0, 1),
		h1:         lipgloss.NewStyle().Bold(true).Foreground(fg),
		section:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		muted:      lipgloss.NewStyle().Foreground(muted),
		accent:     lipgloss.NewStyle().Foreground(accent),
		selected:   lipgloss.NewStyle().Foreground(accent).Bold(true),
		panel:      lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 1),
		card:       lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 2),
		box:        lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0, 1),
		flash:      lipgloss.NewStyle().Foreground(accent).Bold(true),
		warn:       lipgloss.NewStyle().Foreground(warnC),
		ok:         lipgloss.NewStyle().Foreground(okC).Bold(true),
		bad:        lipgloss.NewStyle().Foreground(badC).Bold(true),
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

// acctIndex is an account's slot in m.home.accounts, the order its colour
// comes from. Unknown accounts land after the known ones.
func (m *app) acctIndex(platform, name string) int {
	n := 0
	for i, a := range m.home.accounts {
		if a.platform == platform && a.name == name {
			return i
		}
		n = i + 1
	}
	return n
}

// acctColor is the account's own colour, the same in every chart and tile.
func (m *app) acctColor(platform, name string) color.Color {
	if len(m.st.acctC) == 0 {
		return m.st.platformColor(platform)
	}
	return m.st.acctC[m.acctIndex(platform, name)%len(m.st.acctC)]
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
	p := themes[theme]
	c := func(v [2]string) color.Color { return ld(lipgloss.Color(v[0]), lipgloss.Color(v[1])) }
	accent, muted, line := c(p.accent), c(p.muted), c(p.line)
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
	f.FocusedButton = f.FocusedButton.Foreground(c(p.onAccent)).Background(accent)
	f.TextInput.Cursor = f.TextInput.Cursor.Foreground(accent)
	f.TextInput.Prompt = f.TextInput.Prompt.Foreground(accent)
	t.Blurred = t.Focused
	t.Blurred.Base = t.Blurred.Base.BorderForeground(line)
	t.Blurred.Title = t.Blurred.Title.Foreground(muted).Bold(false)
	return t
}
