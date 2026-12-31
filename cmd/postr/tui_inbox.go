package main

// The comments inbox: newest comments from every YouTube channel and
// Instagram account in one list, with replies.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/youtube"
)

type inboxItem struct {
	at                       time.Time
	platform, account        string
	id, author, text, onPost string
	url                      string
}

type inboxState struct {
	items   []inboxItem
	errs    []string
	sel     int
	loading bool
	seen    time.Time // comments after this are new
	first   int       // first row on screen, for the mouse
}

type inboxMsg struct {
	items []inboxItem
	errs  []string
}

func seenPath() string { p, _ := config.Path("inbox.json"); return p }

func readSeen() time.Time {
	var s struct{ Seen time.Time }
	if b, err := os.ReadFile(seenPath()); err == nil {
		json.Unmarshal(b, &s)
	}
	return s.Seen
}

func writeSeen(t time.Time) {
	b, _ := json.Marshal(struct{ Seen time.Time }{t})
	os.WriteFile(seenPath(), b, 0o600)
}

func (m *app) openInbox() tea.Cmd {
	m.inbox = inboxState{loading: true, seen: readSeen()}
	m.scr = scrInbox
	ctx := m.ctx
	titles := map[string]string{}
	for _, vids := range m.ytVids {
		for _, v := range vids {
			titles[v.ID] = v.Title
		}
	}
	igRecent := map[string][]instagram.Media{}
	for acc, media := range m.igMedia {
		igRecent[acc] = media
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		var out []inboxItem
		var errs []string
		for _, a := range allAccounts() {
			switch a.platform {
			case "youtube":
				c, err := youtube.Open(a.name)
				if err != nil {
					errs = append(errs, "YouTube "+a.name+": "+err.Error())
					continue
				}
				ch, err := c.Channel(ctx)
				if err != nil {
					errs = append(errs, "YouTube "+a.name+": "+err.Error())
					continue
				}
				cs, err := c.ChannelComments(ctx, ch.ID, 50)
				if err != nil {
					errs = append(errs, "YouTube "+a.name+": "+err.Error())
					continue
				}
				var unknown []string
				for _, x := range cs {
					if titles[x.VideoID] == "" {
						unknown = append(unknown, x.VideoID)
					}
				}
				if vs, err := c.Videos(ctx, unknown[:min(50, len(unknown))]); err == nil {
					for _, v := range vs {
						titles[v.ID] = v.Title
					}
				}
				for _, x := range cs {
					if x.Author == ch.Handle || x.Author == "@"+strings.TrimPrefix(ch.Handle, "@") || x.Author == ch.Title {
						continue // your own
					}
					t, _ := time.Parse(time.RFC3339, x.Published)
					out = append(out, inboxItem{at: t, platform: "youtube", account: a.name, id: x.ID, author: x.Author,
						text: x.Text, onPost: or(titles[x.VideoID], x.VideoID), url: "https://www.youtube.com/watch?v=" + x.VideoID + "&lc=" + x.ID})
				}
			case "instagram":
				c, err := instagram.Open(a.name)
				if err != nil {
					errs = append(errs, "Instagram "+a.name+": "+err.Error())
					continue
				}
				media := igRecent[a.name]
				if len(media) == 0 {
					if media, err = c.List(ctx, 25); err != nil {
						errs = append(errs, "Instagram "+a.name+": "+err.Error())
						continue
					}
				}
				for _, x := range media[:min(25, len(media))] {
					if x.Comments == 0 {
						continue
					}
					cs, err := c.Comments(ctx, x.ID, 20)
					if err != nil {
						errs = append(errs, "Instagram "+a.name+": "+err.Error())
						break
					}
					first, _, _ := strings.Cut(x.Caption, "\n")
					for _, cm := range cs {
						if strings.EqualFold(cm.Username, a.name) {
							continue // your own
						}
						t, _ := time.Parse("2006-01-02T15:04:05-0700", cm.Timestamp)
						out = append(out, inboxItem{at: t, platform: "instagram", account: a.name, id: cm.ID, author: "@" + cm.Username,
							text: cm.Text, onPost: first, url: x.Permalink})
					}
				}
			}
		}
		sort.Slice(out, func(a, b int) bool { return out[a].at.After(out[b].at) })
		return inboxMsg{out, errs}
	}
}

func (m *app) viewInbox(mw, mh int) string {
	in := &m.inbox
	var b strings.Builder
	newN := 0
	for _, it := range in.items {
		if it.at.After(in.seen) {
			newN++
		}
	}
	head := m.st.section.Render("Comments") + m.st.muted.Render(fmt.Sprintf("   %d, %d new since you last looked", len(in.items), newN))
	if in.loading {
		head = m.st.section.Render("Comments") + "  " + m.spin.View() + m.st.muted.Render(" loading every account")
	}
	b.WriteString(head + "\n")
	for _, e := range in.errs {
		b.WriteString(m.st.warn.Render("  "+oneLine(e, mw-4)) + "\n")
	}
	b.WriteString("\n")
	per := 3 // lines per comment
	fit := max(1, (mh-4-len(in.errs))/per)
	in.first = max(0, min(in.sel-fit/2, len(in.items)-fit))
	var rows []string
	for i := in.first; i < len(in.items) && i < in.first+fit; i++ {
		it := in.items[i]
		mark := "  "
		if it.at.After(in.seen) {
			mark = m.st.accent.Render("● ")
		}
		who := lipgloss.NewStyle().Foreground(m.st.platformColor(it.platform)).Render(platformShort(it.platform)+" "+it.account) +
			"  " + lipgloss.NewStyle().Bold(true).Render(it.author) + m.st.muted.Render("  "+when(it.at)+"  on "+oneLine(it.onPost, 50))
		text := "    " + oneLine(it.text, mw-6)
		line := mark + who + "\n" + text
		if i == in.sel {
			line = lipgloss.NewStyle().Border(lipgloss.NormalBorder(), false, false, false, true).BorderForeground(m.st.accentC).Render(line)
		} else {
			line = " " + strings.ReplaceAll(line, "\n", "\n ")
		}
		rows = append(rows, line)
	}
	if len(in.items) == 0 && !in.loading {
		rows = append(rows, m.st.muted.Render("  No comments on your recent posts."))
	}
	list := strings.Join(rows, "\n\n")
	m.anchor("inbox", list)
	return b.String() + list
}

func (m *app) updateInbox(msg tea.Msg) (tea.Model, tea.Cmd) {
	in := &m.inbox
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "down", "j":
			in.sel = min(len(in.items)-1, in.sel+1)
		case "up", "k":
			in.sel = max(0, in.sel-1)
		case "esc", "q":
			if !in.loading {
				writeSeen(time.Now())
			}
			m.scr = scrMain
		case "w":
			if in.sel < len(in.items) {
				m.openURL(in.items[in.sel].url)
			}
		case "r":
			return m, m.openInbox()
		case "enter":
			if in.sel < len(in.items) {
				return m, m.inboxReply(in.items[in.sel])
			}
		}
	}
	return m, nil
}

func (m *app) inboxReply(it inboxItem) tea.Cmd {
	text := ""
	ctx := m.ctx
	return m.showForm("Reply to "+it.author, scrInbox, func() tea.Cmd {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		where := platformName(it.platform) + " " + it.account
		return m.review(review{
			title: "Reply on " + platformName(it.platform), back: scrInbox, body: text,
			facts: []string{m.fact("to", it.author), m.fact("their comment", oneLine(it.text, 80)), m.fact("as", where)},
			send: func() tea.Cmd {
				return m.run("Replying to "+it.author, scrInbox, func() error {
					if it.platform == "youtube" {
						c, err := youtube.Open(it.account)
						if err != nil {
							return err
						}
						return c.Reply(ctx, it.id, text)
					}
					c, err := instagram.Open(it.account)
					if err != nil {
						return err
					}
					return c.Reply(ctx, it.id, text)
				}, nil)
			},
			dry: func(ctx context.Context) []check { return loginCheck(ctx, it.platform, it.account) },
		})
	}, huh.NewGroup(huh.NewNote().Title(it.author).Description(it.text),
		huh.NewText().Title("Your reply").Lines(4).Value(&text)))
}

// clickInbox selects a comment, or replies when it was already selected.
func (m *app) clickInbox(ms tea.Mouse) tea.Cmd {
	y, ok := m.at("inbox")
	if !ok || ms.Y < y {
		return nil
	}
	i := m.inbox.first + (ms.Y-y)/3
	if i >= len(m.inbox.items) {
		return nil
	}
	m.hit = true
	if i == m.inbox.sel && !m.selectOnly {
		it := m.inbox.items[i]
		return m.openOnRelease(ms, func() tea.Cmd { return m.inboxReply(it) })
	}
	m.inbox.sel = i
	return nil
}
