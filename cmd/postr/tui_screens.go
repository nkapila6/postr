package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

// --- YouTube videos list ---

type videoItem struct{ v youtube.Video }

func (i videoItem) FilterValue() string { return i.v.Title + " " + i.v.ID }

// videoDelegate draws one row: status badge, length, views, title.
type videoDelegate struct{ st *styles }

func (d videoDelegate) Height() int                         { return 1 }
func (d videoDelegate) Spacing() int                        { return 0 }
func (d videoDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d videoDelegate) Render(w io.Writer, m list.Model, index int, it list.Item) {
	v := it.(videoItem).v
	badge := d.badge(v)
	views := fmt.Sprintf("%7d", v.Views)
	title := v.Title
	room := m.Width() - 32
	if room > 0 && len([]rune(title)) > room {
		title = string([]rune(title)[:room-1]) + "..."
	}
	line := fmt.Sprintf("%s %6s %s  %s", badge, clock(v.Seconds), d.st.muted.Render(views), title)
	if index == m.Index() {
		fmt.Fprint(w, d.st.selected.Render("> ")+line)
		return
	}
	fmt.Fprint(w, "  "+line)
}

func (d videoDelegate) badge(v youtube.Video) string {
	pad := lipgloss.NewStyle().Width(10)
	switch {
	case v.Scheduled():
		return pad.Inherit(d.st.accent).Render("scheduled")
	case v.Privacy == "public":
		return pad.Inherit(d.st.ok.UnsetBold()).Render("public")
	case v.Privacy == "unlisted":
		return pad.Inherit(d.st.warn).Render("unlisted")
	}
	return pad.Inherit(d.st.muted).Render(v.Privacy)
}

func (m *app) loadVideos() tea.Cmd {
	yt, ctx := m.yt, m.ctx
	m.scr, m.task, m.running, m.taskErr, m.logs = scrTask, "Loading videos from "+yt.Account, true, nil, nil
	m.logView.SetContent("")
	return tea.Batch(m.spin.Tick, func() tea.Msg {
		v, err := yt.List(ctx, 50)
		return videosMsg{v, err}
	})
}

func (m *app) setVideos() {
	items := make([]list.Item, len(m.vids))
	for i, v := range m.vids {
		items[i] = videoItem{v}
	}
	mw, mh := m.mainSize()
	m.vlist = list.New(items, videoDelegate{&m.st}, mw-1, mh)
	m.vlist.Title = fmt.Sprintf("%s  %d videos", m.yt.Account, len(m.vids))
	m.vlist.Styles.Title = m.st.h1
	m.vlist.SetShowHelp(false)
	m.vlist.SetStatusBarItemName("video", "videos")
	m.running = false
}

func (m *app) updateVideos(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && m.vlist.FilterState() != list.Filtering {
		switch k.String() {
		case "esc", "q":
			if m.vlist.FilterState() == list.FilterApplied {
				m.vlist.ResetFilter()
				return m, nil
			}
			m.scr = scrHome
			return m, nil
		case "enter":
			if it, ok := m.vlist.SelectedItem().(videoItem); ok {
				m.video, m.vaction, m.scr = it.v, 0, scrVideo
			}
			return m, nil
		case "c":
			// switch channel
			m.yt = nil
			m.scr = scrHome
			return m, m.withYT(m.loadVideos)
		}
	}
	var cmd tea.Cmd
	m.vlist, cmd = m.vlist.Update(msg)
	return m, cmd
}

// --- one video ---

var videoActions = []string{
	"Edit title, description, tags",
	"Change visibility",
	"Publish now",
	"Reschedule",
	"Comments",
	"Add captions",
	"Set thumbnail",
	"Add to playlist",
	"Delete",
	"Back",
}

func (m *app) updateVideo(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "up", "k":
		m.vaction = (m.vaction - 1 + len(videoActions)) % len(videoActions)
	case "down", "j":
		m.vaction = (m.vaction + 1) % len(videoActions)
	case "esc", "q":
		m.scr = scrVideos
	case "enter":
		return m, m.videoAction(videoActions[m.vaction])
	}
	return m, nil
}

// refresh reloads the open video after a change, then shows it again.
func (m *app) refresh() tea.Cmd {
	yt, ctx, id := m.yt, m.ctx, m.video.ID
	return func() tea.Msg {
		v, err := yt.Video(ctx, id)
		if err != nil {
			return videosMsg{nil, err}
		}
		vids, err := yt.List(ctx, 50)
		if err != nil {
			vids = nil
		}
		return videoRefreshed{v, vids}
	}
}

type videoRefreshed struct {
	v    youtube.Video
	vids []youtube.Video
}

func (m *app) videoTask(name string, work func() error) tea.Cmd {
	return m.run(name, scrVideo, work, m.refresh)
}

func (m *app) videoAction(a string) tea.Cmd {
	yt, ctx, v := m.yt, m.ctx, m.video
	id := v.ID
	switch a {
	case "Edit title, description, tags":
		title, desc, tags := v.Title, v.Description, strings.Join(v.Tags, ", ")
		return m.showForm("Edit: "+v.Title, scrVideo, func() tea.Cmd {
			return m.videoTask("Saving", func() error {
				return yt.Update(ctx, id, func(sn, _ map[string]any) {
					sn["title"], sn["description"], sn["tags"] = title, desc, splitTags(tags)
				})
			})
		},
			huh.NewGroup(
				huh.NewInput().Title("Title").CharLimit(100).Value(&title),
				huh.NewText().Title("Description").Lines(10).CharLimit(5000).Value(&desc),
				huh.NewInput().Title("Tags").Description("comma separated, replaces all").Value(&tags),
			))
	case "Change visibility":
		p := v.Privacy
		return m.showForm("Visibility: "+v.Title, scrVideo, func() tea.Cmd {
			return m.videoTask("Setting "+p, func() error {
				return yt.Update(ctx, id, func(_, st map[string]any) {
					st["privacyStatus"] = p
					delete(st, "publishAt")
				})
			})
		}, huh.NewGroup(huh.NewSelect[string]().Title("Visibility").
			Options(huh.NewOptions("public", "unlisted", "private")...).Value(&p)))
	case "Publish now":
		yes := false
		return m.showForm("Publish: "+v.Title, scrVideo, func() tea.Cmd {
			if !yes {
				return nil
			}
			return m.videoTask("Publishing", func() error { return publishAt(ctx, yt, id, "") })
		}, huh.NewGroup(huh.NewConfirm().Title("Make it public now?").Affirmative("Publish").Negative("Cancel").Value(&yes)))
	case "Reschedule":
		when := "tomorrow 18:00"
		return m.showForm("Reschedule: "+v.Title, scrVideo, func() tea.Cmd {
			return m.videoTask("Rescheduling", func() error { return publishAt(ctx, yt, id, when) })
		}, huh.NewGroup(huh.NewInput().Title("Go public at").Value(&when).Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return errors.New("required")
			}
			return validWhen(s)
		})))
	case "Comments":
		return m.run("Comments on "+v.Title, scrVideo, func() error {
			cs, err := yt.Comments(ctx, id, 20)
			if err != nil {
				return err
			}
			if len(cs) == 0 {
				fmt.Println("no comments yet")
			}
			for _, c := range cs {
				fmt.Printf("%s  (%d likes, %d replies)\n  %s\n\n", c.Author, c.Likes, c.Replies, strings.ReplaceAll(c.Text, "\n", "\n  "))
			}
			m.comments = cs
			return nil
		}, m.replyForm)
	case "Add captions":
		var file string
		lang := "en"
		return m.showForm("Captions: "+v.Title, scrVideo, func() tea.Cmd {
			return m.videoTask("Adding captions", func() error {
				return yt.AddCaptions(ctx, id, expandHome(strings.TrimSpace(file)), lang, "")
			})
		}, huh.NewGroup(
			huh.NewInput().Title(".srt or .vtt file").Value(&file).Validate(validFile),
			huh.NewInput().Title("Language").Value(&lang),
		))
	case "Set thumbnail":
		var file string
		return m.showForm("Thumbnail: "+v.Title, scrVideo, func() tea.Cmd {
			return m.videoTask("Setting thumbnail", func() error {
				return yt.SetThumbnail(ctx, id, expandHome(strings.TrimSpace(file)))
			})
		}, huh.NewGroup(huh.NewInput().Title("Image file").Description("JPG or PNG, under 2 MB").Value(&file).Validate(validFile)))
	case "Add to playlist":
		return func() tea.Msg {
			pls, err := yt.Playlists(ctx)
			return playlistsMsg{pls, err}
		}
	case "Delete":
		var typed string
		return m.showForm("Delete: "+v.Title, scrVideo, func() tea.Cmd {
			return m.run("Deleting "+v.Title, scrVideos, func() error { return yt.Delete(ctx, id) }, m.loadVideos)
		}, huh.NewGroup(huh.NewInput().Title("Type the title to delete it for good").
			Description(v.Title).Value(&typed).Validate(func(s string) error {
			if strings.TrimSpace(s) != strings.TrimSpace(v.Title) {
				return errors.New("doesn't match; esc to keep it")
			}
			return nil
		})))
	}
	m.scr = scrVideos
	return nil
}

// replyForm offers a reply after the comments were shown. Esc skips it.
func (m *app) replyForm() tea.Cmd {
	if len(m.comments) == 0 {
		return nil
	}
	yt, ctx, cs := m.yt, m.ctx, m.comments
	opts := []huh.Option[int]{huh.NewOption("no reply", -1)}
	for i, c := range cs {
		t := strings.ReplaceAll(c.Text, "\n", " ")
		if len([]rune(t)) > 60 {
			t = string([]rune(t)[:59]) + "..."
		}
		opts = append(opts, huh.NewOption(c.Author+": "+t, i))
	}
	pickI, text := -1, ""
	return m.showForm("Reply to a comment", scrVideo, func() tea.Cmd {
		if pickI < 0 || strings.TrimSpace(text) == "" {
			return nil
		}
		return m.run("Replying to "+cs[pickI].Author, scrVideo, func() error { return yt.Reply(ctx, cs[pickI].ID, text) }, nil)
	},
		huh.NewGroup(huh.NewSelect[int]().Title("Which comment").Options(opts...).Value(&pickI)),
		huh.NewGroup(huh.NewText().Title("Reply").Lines(4).Value(&text)).WithHideFunc(func() bool { return pickI < 0 }),
	)
}

func (m *app) playlistForm(pls []youtube.Playlist) tea.Cmd {
	yt, ctx, id := m.yt, m.ctx, m.video.ID
	opts := []huh.Option[string]{huh.NewOption("+ new playlist", "")}
	for _, p := range pls {
		opts = append(opts, huh.NewOption(fmt.Sprintf("%-9s %s", p.Privacy, p.Title), p.ID))
	}
	plID, newTitle, newPriv := "", "", "public"
	return m.showForm("Add to playlist", scrVideo, func() tea.Cmd {
		return m.videoTask("Adding to playlist", func() error {
			target := plID
			if target == "" {
				var err error
				if target, err = yt.CreatePlaylist(ctx, newTitle, newPriv); err != nil {
					return err
				}
				fmt.Println("created playlist", newTitle)
			}
			return yt.AddToPlaylist(ctx, target, id)
		})
	},
		huh.NewGroup(huh.NewSelect[string]().Title("Playlist").Options(opts...).Value(&plID)),
		huh.NewGroup(
			huh.NewInput().Title("New playlist title").Value(&newTitle).Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New("required")
				}
				return nil
			}),
			huh.NewSelect[string]().Title("Visibility").Options(huh.NewOptions("public", "unlisted", "private")...).Value(&newPriv),
		).WithHideFunc(func() bool { return plID != "" }),
	)
}

func (m *app) viewVideo(mw int) string {
	v := m.video
	var b strings.Builder
	b.WriteString(m.st.h1.Render(v.Title) + "\n")
	b.WriteString(videoDelegate{&m.st}.badge(v) + " " + m.st.muted.Render("https://youtu.be/"+v.ID) + "\n")
	facts := fmt.Sprintf("%s long   %d views   %d likes   %d comments", clock(v.Seconds), v.Views, v.Likes, v.Comments)
	if v.Scheduled() {
		if t, err := time.Parse(time.RFC3339, v.PublishAt); err == nil {
			facts = "goes public " + t.Local().Format("Mon Jan 02 15:04") + "   " + facts
		}
	} else if t, err := time.Parse(time.RFC3339, v.Published); err == nil {
		facts = "uploaded " + t.Local().Format("Jan 02 2006") + "   " + facts
	}
	b.WriteString(m.st.muted.Render(facts) + "\n\n")

	var acts strings.Builder
	for i, a := range videoActions {
		if i == m.vaction {
			acts.WriteString(m.st.selected.Render("> "+a) + "\n")
		} else {
			acts.WriteString("  " + a + "\n")
		}
	}
	left := m.st.box.Width(34).Render(strings.TrimRight(acts.String(), "\n"))

	desc := v.Description
	if desc == "" {
		desc = m.st.muted.Render("(no description)")
	}
	if len(v.Tags) > 0 {
		desc += "\n\n" + m.st.muted.Render("tags: "+strings.Join(v.Tags, ", "))
	}
	right := m.st.box.Width(max(20, mw-40)).MaxHeight(len(videoActions) + 2).Render(desc)
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right))
	return b.String()
}

// --- queue ---

func loadJobs() tea.Cmd {
	return func() tea.Msg {
		store, err := queue.Open()
		if err != nil {
			return jobsMsg{nil, err}
		}
		jobs, err := store.List()
		return jobsMsg{jobs, err}
	}
}

func (m *app) updateQueue(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "up", "k":
		m.qsel = max(0, m.qsel-1)
	case "down", "j":
		m.qsel = min(len(m.jobs)-1, m.qsel+1)
	case "esc", "q":
		m.scr = scrHome
		return m, loadHome(m.dir)
	case "x", "d", "delete":
		if len(m.jobs) == 0 {
			return m, nil
		}
		j := m.jobs[m.qsel]
		yes := false
		return m, m.showForm("Cancel queued post", scrQueue, func() tea.Cmd {
			if !yes {
				return nil
			}
			return m.queueEdit("removed "+jobLabel(j), func(s *queue.Store) error { return s.Remove(j.ID) })
		}, huh.NewGroup(huh.NewConfirm().Title("Remove this post from the queue?").
			Description(jobLabel(j)+"\n"+j.At.Local().Format("Mon Jan 02 15:04")).
			Affirmative("Remove").Negative("Keep").Value(&yes)))
	case "r":
		if len(m.jobs) == 0 {
			return m, nil
		}
		j := m.jobs[m.qsel]
		if j.Status == queue.Pending && j.Attempts == 0 {
			m.flash = "that one hasn't failed"
			return m, nil
		}
		return m, m.queueEdit("will retry "+jobLabel(j), func(s *queue.Store) error {
			return s.Edit(j.ID, func(j *queue.Job) error {
				j.Status, j.Attempts, j.NextTry = queue.Pending, 0, time.Time{}
				return nil
			})
		})
	}
	return m, nil
}

func (m *app) queueEdit(done string, fn func(*queue.Store) error) tea.Cmd {
	store, err := queue.Open()
	if err == nil {
		err = fn(store)
	}
	if err != nil {
		return m.fail("Queue", err)
	}
	m.flash = done
	return loadJobs()
}

func (m *app) viewQueue(mw int) string {
	var b strings.Builder
	b.WriteString(m.st.h1.Render("Queue") + "  " + m.st.muted.Render("Instagram and LinkedIn posts waiting for their time") + "\n\n")
	if len(m.jobs) == 0 {
		b.WriteString(m.st.muted.Render("empty") + "\n")
		return b.String()
	}
	if ok, known := daemonRunning(); known && !ok {
		b.WriteString(m.st.warn.Render("The scheduler isn't running; nothing here will post. Run: postr daemon install") + "\n\n")
	}
	_, mh := m.mainSize()
	start := max(0, m.qsel-(mh-8))
	for i := start; i < len(m.jobs) && i < start+mh-6; i++ {
		j := m.jobs[i]
		st := m.st.muted.Render(fmt.Sprintf("%-8s", j.Status))
		switch j.Status {
		case queue.Done:
			st = m.st.ok.UnsetBold().Render(fmt.Sprintf("%-8s", "posted"))
		case queue.Failed:
			st = m.st.bad.UnsetBold().Render(fmt.Sprintf("%-8s", "failed"))
		case queue.Pending:
			if j.Attempts > 0 {
				st = m.st.warn.Render(fmt.Sprintf("%-8s", "retrying"))
			} else {
				st = m.st.accent.Render(fmt.Sprintf("%-8s", "waiting"))
			}
		}
		line := fmt.Sprintf("%s  %s  %-10s %s", st, j.At.Local().Format("Mon Jan 02 15:04"),
			strings.Join(j.Spec.Targets, ","), jobLabel(j))
		if i == m.qsel {
			b.WriteString(m.st.selected.Render("> ") + line + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	j := m.jobs[m.qsel]
	if d := detail(j); d != "" {
		b.WriteString("\n" + m.st.muted.Render(wrap(d, max(30, mw-4))) + "\n")
	}
	return b.String()
}
