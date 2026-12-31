package main

// Every action that changes something on YouTube, Instagram or LinkedIn goes
// through a review screen first: what will be sent, then enter to send it,
// d for a dry run (read-only checks), e to go back and edit. Preview mode is on
// when postr starts; in it nothing is ever sent and enter only runs the checks.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/service"
	"github.com/nkapila6/postr/internal/youtube"
)

type level int

const (
	lvOK level = iota
	lvWarn
	lvBad
)

type check struct {
	lv   level
	text string
}

func ok(f string, a ...any) check   { return check{lvOK, fmt.Sprintf(f, a...)} }
func warn(f string, a ...any) check { return check{lvWarn, fmt.Sprintf(f, a...)} }
func bad(f string, a ...any) check  { return check{lvBad, fmt.Sprintf(f, a...)} }

type review struct {
	title string
	facts []string // what goes where, one line each
	body  string   // the text exactly as it will be sent
	view  func(w int) string
	spec  *post.Spec // set for a single post: shown as phone previews
	send  func() tea.Cmd
	dry   func(ctx context.Context) []check
	edit  func() tea.Cmd
	back  screen
	// local changes only this machine, so preview doesn't hold it back
	local bool

	checked  bool
	checking bool
	sent     bool
	results  []check
}

type dryMsg []check

// review shows r. In preview mode the checks start straight away.
func (m *app) review(r review) tea.Cmd {
	m.rv, m.scr = r, scrReview
	if m.dry {
		return m.dryRun()
	}
	return nil
}

func (m *app) dryRun() tea.Cmd {
	if m.rv.dry == nil || m.rv.checking {
		return nil
	}
	m.rv.checking, m.rv.results = true, nil
	ctx, f := m.ctx, m.rv.dry
	return tea.Batch(m.spin.Tick, func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return dryMsg(f(ctx))
	})
}

func (m *app) updateReview(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case dryMsg:
		m.rv.checking, m.rv.checked, m.rv.results = false, true, msg
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "q":
			m.scr = m.rv.back
		case "e":
			if m.rv.edit != nil {
				return m, m.rv.edit()
			}
		case "d":
			return m, m.dryRun()
		case "D":
			m.dry = !m.dry
		case "enter":
			if m.dry && !m.rv.local {
				return m, m.dryRun()
			}
			if m.rv.checking || m.rv.sent {
				return m, nil
			}
			// leave before sending: a send that only edits the queue doesn't
			// change screens, and every extra enter here queued another copy
			m.rv.sent, m.scr = true, m.rv.back
			return m, m.rv.send()
		}
	}
	return m, nil
}

func (m *app) viewReview(mw int) string {
	r := m.rv
	// phone previews sit on the right when there's room, under everything when not
	phones := ""
	if r.spec != nil {
		phones = m.phones(r.spec, max(phoneW+4, mw/2))
	}
	if phones != "" {
		r.body = ""
		if pw := lipgloss.Width(phones); mw-pw >= 60 {
			left := lipgloss.NewStyle().Width(mw - pw - 2).Render(m.reviewText(r, mw-pw-2))
			return lipgloss.JoinHorizontal(lipgloss.Top, left, "  ", phones)
		}
		return m.reviewText(r, mw) + "\n" + phones
	}
	return m.reviewText(r, mw)
}

func (m *app) reviewText(r review, mw int) string {
	var b strings.Builder
	b.WriteString(m.st.section.Render(r.title) + "\n\n")
	for _, f := range r.facts {
		b.WriteString(" " + f + "\n")
	}
	if r.view != nil {
		b.WriteString(r.view(mw) + "\n")
	}
	if r.body != "" {
		b.WriteString("\n" + m.st.box.Width(min(mw-2, 92)).Render(wrap(highlightMentions(m, r.body), min(mw-6, 88))) + "\n")
	}
	b.WriteString("\n")
	switch {
	case r.checking:
		b.WriteString(m.spin.View() + " checking, nothing is being sent\n")
	case r.checked:
		b.WriteString(m.st.section.Render("Dry run") + m.st.muted.Render("  read-only checks, nothing was sent") + "\n")
		worst := lvOK
		for _, c := range r.results {
			mark := m.st.ok.Render("ok  ")
			switch c.lv {
			case lvWarn:
				mark = m.st.warn.Render("note")
			case lvBad:
				mark = m.st.bad.Render("fail")
			}
			worst = max(worst, c.lv)
			b.WriteString(" " + mark + " " + c.text + "\n")
		}
		b.WriteString("\n")
		switch {
		case worst == lvBad:
			b.WriteString(m.st.bad.Render(" This would fail. e to fix it, esc to drop it.") + "\n")
		case m.dry:
			b.WriteString(m.st.muted.Render(" Looks good. Preview: nothing was sent from the app. D switches to live, then enter posts.") + "\n")
		default:
			b.WriteString(m.st.ok.Render(" Looks good. enter sends it.") + "\n")
		}
	case m.dry && !r.local:
		b.WriteString(m.st.warn.Render(" Preview: enter only checks. D switches to live to post for real.") + "\n")
	}
	return b.String()
}

func (m *app) reviewHelp() string {
	parts := []string{}
	if m.rv.local {
		parts = append(parts, "enter go ahead")
	} else if m.dry {
		parts = append(parts, "enter/d dry run", "D app sends live")
	} else {
		parts = append(parts, "enter send", "d dry run", "D back to preview")
	}
	if m.rv.edit != nil {
		parts = append(parts, "e edit")
	}
	return strings.Join(append(parts, "esc cancel"), "  ")
}

var mentionRe = regexp.MustCompile(`@\[([^\]\n]+)\]\((urn:li:(?:person|organization):[A-Za-z0-9_-]+)\)`)

// highlightMentions colours LinkedIn tags so you can see they'll become links.
func highlightMentions(m *app, s string) string {
	return mentionRe.ReplaceAllStringFunc(s, func(t string) string {
		name := mentionRe.FindStringSubmatch(t)[1]
		return lipgloss.NewStyle().Foreground(m.st.liC).Bold(true).Render("@" + name)
	})
}

// --- checks shared by the flows ---

func fileCheck(path string) check {
	st, err := os.Stat(path)
	if err != nil {
		return bad("%s: not found", path)
	}
	kind := post.MediaKind(path)
	if kind == "" {
		kind = "file"
	}
	return ok("%s %s, %s", kind, filepath.Base(path), size(st.Size()))
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", max(1, n>>10))
}

func ytLoginCheck(ctx context.Context, acc string) check {
	c, err := youtube.Open(acc)
	if err != nil {
		return bad("YouTube %s: %v", acc, err)
	}
	ch, err := c.Channel(ctx)
	if err != nil {
		return bad("YouTube %s login: %v", acc, err)
	}
	return ok("YouTube login works: %s", ch.Title)
}

func igLoginCheck(ctx context.Context, acc string) []check {
	c, err := instagram.Open(acc)
	if err != nil {
		return []check{bad("Instagram %s: %v", acc, err)}
	}
	me, err := c.Me(ctx)
	if err != nil {
		return []check{bad("Instagram %s login: %v", acc, err)}
	}
	out := []check{ok("Instagram login works: @%s", me.Username)}
	used, total, err := c.Quota(ctx)
	switch {
	case err != nil:
		out = append(out, warn("couldn't read today's posting limit: %v", err))
	case used >= total:
		out = append(out, bad("daily limit reached: %d of %d posts in the last 24h", used, total))
	default:
		out = append(out, ok("%d of %d posts left in the last 24h", total-used, total))
	}
	return out
}

func liLoginCheck(ctx context.Context, acc string) check {
	accs, _ := linkedin.Accounts()
	page := false
	for _, a := range accs {
		if a.Name == acc {
			page = a.Page()
		}
	}
	src, err := source(linkedin.ProfileName(acc))
	if err != nil {
		return bad("LinkedIn %s: %v", acc, err)
	}
	if page {
		if _, err := linkedin.New(src).Orgs(ctx); err != nil {
			return bad("LinkedIn %s login: %v", acc, err)
		}
		return ok("LinkedIn page login works")
	}
	_, name, err := linkedin.MeWithName(ctx, src)
	if err != nil {
		return bad("LinkedIn %s login: %v", acc, err)
	}
	return ok("LinkedIn login works: %s", name)
}

func loginCheck(ctx context.Context, platform, acc string) []check {
	switch platform {
	case "youtube":
		return []check{ytLoginCheck(ctx, acc)}
	case "instagram":
		return igLoginCheck(ctx, acc)
	case "linkedin":
		return []check{liLoginCheck(ctx, acc)}
	}
	return nil
}

// whenCheck says how a post goes out: now, or queued for the scheduler.
func whenCheck(at *time.Time) check {
	if at == nil || time.Until(*at) <= time.Minute {
		return ok("goes out as soon as you press enter")
	}
	if on, known := service.Running(); known && !on {
		return warn("queued for %s, but the scheduler is off: turn it on in Accounts (i) or it won't go out", at.Format("Mon Jan 02 15:04"))
	}
	return ok("queued for %s, the scheduler sends it", at.Format("Mon Jan 02 15:04"))
}

// liTextChecks explains how LinkedIn will see the text.
func liTextChecks(text string) []check {
	var out []check
	if n := len([]rune(text)); n > 3000 {
		out = append(out, bad("text is %d characters, LinkedIn allows 3000", n))
	}
	tags := mentionRe.FindAllStringSubmatch(text, -1)
	if len(tags) > 0 {
		var names []string
		for _, t := range tags {
			names = append(names, t[1])
		}
		out = append(out, ok("%d tag(s): %s (the name must match their LinkedIn name exactly)", len(tags), strings.Join(names, ", ")))
	}
	if rest := mentionRe.ReplaceAllString(text, ""); strings.Contains(rest, "@") {
		out = append(out, warn("a plain @ isn't a tag on LinkedIn; it posts as text. Use @[Name](urn:li:organization:ID)"))
	}
	return out
}

func whenText(at *time.Time) string {
	if at == nil || time.Until(*at) <= time.Minute {
		return "now"
	}
	return at.Format("Mon Jan 02 15:04")
}

func (m *app) fact(k, v string) string {
	return m.st.muted.Render(fmt.Sprintf("%-11s", k)) + v
}
