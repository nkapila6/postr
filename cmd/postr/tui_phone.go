package main

// Phone previews on the review screen: roughly how the post will look in the
// app, cut where the app cuts it.

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
)

const phoneW = 36

func specThumb(s *post.Spec, platform string) string {
	c := *s
	c.Targets = []string{platform}
	if platform != "instagram" {
		c.Instagram = nil
	}
	if platform != "linkedin" {
		c.LinkedIn = nil
	}
	return jobThumb(&queue.Job{Spec: c})
}

// cutAt shortens text the way a feed does, at n runes, on a word if it can.
func cutAt(s string, n int) (string, bool) {
	r := []rune(s)
	if len(r) <= n {
		return s, false
	}
	cut := string(r[:n])
	if i := strings.LastIndexAny(cut, " \n"); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " \n"), true
}

func (m *app) tagged(s string) string {
	return hashtagRe.ReplaceAllStringFunc(s, func(t string) string {
		lead := ""
		if t[0] == ' ' || t[0] == '\n' || t[0] == '\t' {
			lead, t = t[:1], t[1:]
		}
		return lead + m.st.accent.Render(t)
	})
}

func (m *app) phone(platform string, s *post.Spec) string {
	inner := phoneW - 4
	var b strings.Builder
	pic := m.thumbFor(specThumb(s, platform))
	head := func(name string) {
		b.WriteString(lipgloss.NewStyle().Foreground(m.st.platformColor(platform)).Render("● ") + lipgloss.NewStyle().Bold(true).Render(oneLine(name, inner-2)) + "\n")
	}
	switch platform {
	case "instagram":
		g := s.Instagram
		head("@" + g.Account)
		if pic != "" {
			b.WriteString(pic + "\n")
		}
		c := or(g.Caption, s.Text)
		short, more := cutAt(c, 125)
		short = m.tagged(wrap(short, inner))
		if more {
			short += m.st.muted.Render("... more")
		}
		b.WriteString(lipgloss.NewStyle().Bold(true).Render(g.Account) + " " + short)
	case "youtube":
		y := s.YouTube
		if pic != "" {
			b.WriteString(pic + "\n")
		}
		t, more := cutAt(y.Title, 70)
		if more {
			t += "..."
		}
		b.WriteString(lipgloss.NewStyle().Bold(true).Render(wrap(t, inner)) + "\n")
		b.WriteString(m.st.muted.Render(y.Account))
	case "linkedin":
		l := s.LinkedIn
		head(or(l.Account, "you"))
		t, more := cutAt(or(l.Text, s.Text), 210)
		t = m.tagged(wrap(t, inner))
		if more {
			t += m.st.muted.Render("...see more")
		}
		b.WriteString(t)
		if pic != "" {
			b.WriteString("\n" + pic)
		}
	}
	title := m.st.muted.Render(" " + platformName(platform) + " ")
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(m.st.lineC).
		Width(phoneW).Padding(0, 1).Render(strings.TrimRight(b.String(), "\n"))
	return title + "\n" + box
}

// phones lays out a preview per platform side by side.
func (m *app) phones(s *post.Spec, mw int) string {
	var ps []string
	for _, t := range post.Order {
		if !s.Has(t) {
			continue
		}
		if (t == "instagram" && s.Instagram == nil) || (t == "youtube" && s.YouTube == nil) || (t == "linkedin" && s.LinkedIn == nil) {
			continue
		}
		ps = append(ps, m.phone(t, s), " ")
	}
	if len(ps) == 0 || mw < phoneW+4 {
		return ""
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, ps[:min(len(ps), 2*max(1, mw/(phoneW+3)))]...)
}

func (m *app) reviewThumbs() []string {
	if m.rv.spec == nil {
		return nil
	}
	var out []string
	for _, t := range m.rv.spec.Targets {
		out = append(out, specThumb(m.rv.spec, t))
	}
	return out
}
