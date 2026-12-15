package main

// Charts come from tuios.dev/plot, which hands back cells tagged with a role
// ("series1", "heat3", "mute"...). This file turns those roles into the
// current theme's colours, so charts follow POSTR_THEME.

import (
	"image/color"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"tuios.dev/plot"
)

// chartMode is braille by default; the charts setting (or POSTR_CHARTS)
// picks blocks or ascii for fonts and terminals that draw braille badly.
var chartMode = chartsMode(settingValue("charts"))

func chartsMode(v string) plot.Mode {
	switch v {
	case "blocks":
		return plot.Blocks
	case "ascii":
		return plot.ASCII
	}
	return plot.Braille
}

func (m *app) roleColor(r plot.Role) color.Color {
	base, k := r.Faded()
	var c color.Color
	switch base {
	case plot.None:
		return nil
	case plot.Fg:
		c = m.st.fgC
	case plot.Dim, plot.Mute:
		c = m.st.mutedC
	case plot.Edge, plot.Track:
		c = m.st.lineC
	case plot.Accent, plot.AccentBright, plot.Series1:
		c = m.st.accentC
	case plot.Success:
		c = m.st.okC
	case plot.Warning:
		c = m.st.warnC
	case plot.Error:
		c = m.st.badC
	case plot.Info, plot.Series4:
		c = m.st.liC
	case plot.Series2:
		c = m.st.ytC
	case plot.Series3:
		c = m.st.igC
	case plot.Series5:
		c = m.st.okC
	case plot.Series6:
		c = m.st.warnC
	case plot.Heat1, plot.Heat2, plot.Heat3, plot.Heat4, plot.Heat5:
		// start a third of the way up, or the lowest shade vanishes into the background
		lv := map[plot.Role]float64{plot.Heat1: 0.35, plot.Heat2: 0.5, plot.Heat3: 0.65, plot.Heat4: 0.8, plot.Heat5: 1}[base]
		c = blend(m.st.lineC, m.st.accentC, lv)
	default:
		c = m.st.mutedC
		if i, ok := acctRoleIndex(base); ok && len(m.st.acctC) > 0 {
			c = m.st.acctC[i%len(m.st.acctC)]
		}
	}
	if k > 0 {
		c = blend(c, m.st.bgC, float64(k)/5)
	}
	return c
}

// platformRole maps a platform to the series role that roleColor paints in
// that platform's colour.
func platformRole(p string) plot.Role {
	switch p {
	case "youtube":
		return plot.Series2
	case "instagram":
		return plot.Series3
	case "linkedin":
		return plot.Series4
	}
	return plot.Series1
}

// acctRole paints a chart mark in an account's colour; see acctColor.
func (m *app) acctRole(platform, name string) plot.Role {
	return plot.Role("acct" + strconv.Itoa(m.acctIndex(platform, name)))
}

func acctRoleIndex(r plot.Role) (int, bool) {
	rest, ok := strings.CutPrefix(string(r), "acct")
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(rest)
	return i, err == nil
}

// draw turns a grid into styled text, one Render per run of same-coloured cells.
func (m *app) draw(g *plot.Grid) string {
	var b strings.Builder
	for y := 0; y < g.H; y++ {
		var run strings.Builder
		var fg, bg plot.Role
		var bold bool
		flush := func() {
			if run.Len() == 0 {
				return
			}
			st := lipgloss.NewStyle()
			if c := m.roleColor(fg); c != nil {
				st = st.Foreground(c)
			}
			if c := m.roleColor(bg); c != nil {
				st = st.Background(c)
			}
			if bold {
				st = st.Bold(true)
			}
			b.WriteString(st.Render(run.String()))
			run.Reset()
		}
		for x := 0; x < g.W; x++ {
			c := g.At(x, y)
			if c.Width == 0 && x > 0 {
				continue // second half of a wide glyph
			}
			t := c.Text
			if t == "" {
				t = " "
			}
			if c.Role != fg || c.Bg != bg || c.Bold != bold {
				flush()
				fg, bg, bold = c.Role, c.Bg, c.Bold
			}
			run.WriteString(t)
		}
		flush()
		if y < g.H-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

const barW = 8

// inlineBar is a plain-text bar for a table cell; the table colours it.
func inlineBar(v, top float64, w int) string {
	if top <= 0 {
		return strings.Repeat(" ", w)
	}
	s := plot.InlineBar{Value: v, Max: top, Style: plot.InlineBlocks}.Draw(w, 1, chartMode).String()
	// the grid trims trailing blanks; pad so the next column lines up
	return s + strings.Repeat(" ", max(0, w-len([]rune(s))))
}
