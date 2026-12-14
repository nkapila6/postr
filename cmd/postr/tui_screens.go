package main

import (
	"errors"
	"fmt"
	"image/color"
	"io"
	"path/filepath"
	"sort"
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

// refresh reloads the open video after a change, then shows it again.
func (m *app) refresh() tea.Cmd {
	yt, ctx, id := m.yt, m.ctx, m.video.ID
	return func() tea.Msg {
		v, err := yt.Video(ctx, id)
		if err != nil {
			return flashMsg("couldn't reload the video: " + oneLine(err.Error(), 80))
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
	return m.run(name, scrDetail, work, m.refresh)
}

func (m *app) videoAction(a string) tea.Cmd {
	yt, ctx, v := m.yt, m.ctx, m.video
	id := v.ID
	switch a {
	case "Edit title, description, tags":
		title, desc, tags := v.Title, v.Description, strings.Join(v.Tags, ", ")
		return m.showForm("Edit: "+v.Title, scrDetail, func() tea.Cmd {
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
		return m.showForm("Visibility: "+v.Title, scrDetail, func() tea.Cmd {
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
		return m.showForm("Publish: "+v.Title, scrDetail, func() tea.Cmd {
			if !yes {
				return nil
			}
			return m.videoTask("Publishing", func() error { return publishAt(ctx, yt, id, "") })
		}, huh.NewGroup(huh.NewConfirm().Title("Make it public now?").Affirmative("Publish").Negative("Cancel").Value(&yes)))
	case "Reschedule":
		when := "tomorrow 18:00"
		return m.showForm("Reschedule: "+v.Title, scrDetail, func() tea.Cmd {
			return m.videoTask("Rescheduling", func() error { return publishAt(ctx, yt, id, when) })
		}, huh.NewGroup(huh.NewInput().Title("Go public at").Value(&when).Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return errors.New("required")
			}
			return validWhen(s)
		})))
	case "Comments":
		return m.run("Comments on "+v.Title, scrDetail, func() error {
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
		return m.showForm("Captions: "+v.Title, scrDetail, func() tea.Cmd {
			return m.videoTask("Adding captions", func() error {
				return yt.AddCaptions(ctx, id, expandHome(strings.TrimSpace(file)), lang, "")
			})
		}, huh.NewGroup(
			huh.NewInput().Title(".srt or .vtt file").Value(&file).Validate(validFile),
			huh.NewInput().Title("Language").Value(&lang),
		))
	case "Set thumbnail":
		var file string
		return m.showForm("Thumbnail: "+v.Title, scrDetail, func() tea.Cmd {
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
		return m.showForm("Delete: "+v.Title, scrDetail, func() tea.Cmd {
			return m.run("Deleting "+v.Title, scrMain, func() error { return yt.Delete(ctx, id) }, func() tea.Cmd {
				m.scr = scrMain
				return m.loadAcc(m.findAcct("youtube", yt.Account), true)
			})
		}, huh.NewGroup(huh.NewInput().Title("Type the title to delete it for good").
			Description(v.Title).Value(&typed).Validate(func(s string) error {
			if strings.TrimSpace(s) != strings.TrimSpace(v.Title) {
				return errors.New("doesn't match; esc to keep it")
			}
			return nil
		})))
	}
	m.scr = scrMain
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
	return m.showForm("Reply to a comment", scrDetail, func() tea.Cmd {
		if pickI < 0 || strings.TrimSpace(text) == "" {
			return nil
		}
		return m.run("Replying to "+cs[pickI].Author, scrDetail, func() error { return yt.Reply(ctx, cs[pickI].ID, text) }, nil)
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
	if m.plBrowse {
		// from the YouTube tab: look at playlists or make one, no video involved
		m.plBrowse = false
		return m.showForm("Playlists on "+yt.Account, scrMain, func() tea.Cmd {
			if plID != "" {
				m.flash = "https://youtube.com/playlist?list=" + plID
				return nil
			}
			return m.run("Creating playlist", scrMain, func() error {
				pid, err := yt.CreatePlaylist(ctx, newTitle, newPriv)
				if err == nil {
					fmt.Println("created", newTitle, "https://youtube.com/playlist?list="+pid)
				}
				return err
			}, nil)
		},
			huh.NewGroup(huh.NewSelect[string]().Title("Playlists (pick one for its link)").Options(opts...).Value(&plID)),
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
	return m.showForm("Add to playlist", scrDetail, func() tea.Cmd {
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

// --- queue ---

type flashMsg string

func loadJobs() tea.Msg {
	store, err := queue.Open()
	if err != nil {
		return jobsMsg{nil, err}
	}
	jobs, err := store.List()
	sort.SliceStable(jobs, func(a, b int) bool { return jobs[a].At.After(jobs[b].At) })
	return jobsMsg{jobs, err}
}

func jobState(j *queue.Job) string {
	switch {
	case j.Status == queue.Done:
		return "posted"
	case j.Status == queue.Failed:
		return "failed"
	case j.Attempts > 0:
		return "retrying"
	}
	return "waiting"
}

func (m *app) viewQueue(mw, mh int) string {
	head := m.st.section.Render("Queue") + "  " + m.st.muted.Render("Instagram and LinkedIn posts waiting for their time, newest first")
	if ok, known := daemonRunning(); known && !ok {
		head += "\n" + m.st.warn.Render("The scheduler is off, so nothing here will go out. Turn it on in Accounts (6, then i), or g to post what's due now.")
	}
	if len(m.jobs) == 0 {
		return head + "\n\n" + m.st.muted.Render("empty")
	}
	rows := make([][]string, len(m.jobs))
	for i, j := range m.jobs {
		rows[i] = []string{jobState(j), when(j.At), strings.Join(j.Spec.Targets, ","), jobLabel(j)}
	}
	out := head + "\n\n" + m.rowsView([]string{"STATE", "WHEN", "TO", "POST"}, rows, mw, mh-5,
		func(r, c int) color.Color {
			switch c {
			case 0:
				return m.stateColor(rows[r][0])
			case 2:
				return m.st.platformColor(m.jobs[r].Spec.Targets[0])
			}
			return nil
		})
	if j := m.jobs[min(m.sel[tabQueue], len(m.jobs)-1)]; len(j.Errors) > 0 {
		out += "\n" + m.st.bad.Render(oneLine(detail(j), mw-4))
	}
	return out
}

func (m *app) keyQueue(key string) tea.Cmd {
	if m.moveSel(key, len(m.jobs)) {
		return nil
	}
	var j *queue.Job
	if len(m.jobs) > 0 {
		j = m.jobs[m.sel[tabQueue]]
	}
	switch key {
	case "enter":
		if j != nil {
			m.jobDetail(j)
		}
	case "x", "d", "delete":
		if j != nil {
			return m.cancelJob(j)
		}
	case "t":
		if j != nil {
			return m.retryJob(j)
		}
	case "g":
		return m.runDue()
	case "f":
		return m.specForm()
	}
	return nil
}

func (m *app) jobDetail(j *queue.Job) {
	facts := []string{
		m.st.pill(jobState(j), m.stateColor(jobState(j))) +
			m.st.muted.Render(fmt.Sprintf("  %s   to %s   tries %d   id %s", when(j.At), strings.Join(j.Spec.Targets, ", "), j.Attempts, j.ID)),
	}
	for t, r := range j.Results {
		facts = append(facts, m.st.dot(t)+" "+r.URL)
	}
	for t, e := range j.Errors {
		facts = append(facts, m.st.bad.Render(platformName(t)+": ")+oneLine(e, 160))
	}
	var body []string
	s := j.Spec
	if s.Instagram != nil {
		media := s.Instagram.Media
		if len(s.Instagram.Carousel) > 0 {
			media = strings.Join(s.Instagram.Carousel, ", ")
		}
		body = append(body, "Instagram ("+s.Instagram.Account+"): "+media+"\n\n"+s.Instagram.Caption)
	}
	if s.LinkedIn != nil {
		body = append(body, "LinkedIn ("+or(s.LinkedIn.Account, "default")+"): "+s.LinkedIn.Media+"\n\n"+s.LinkedIn.Text)
	}
	if s.YouTube != nil {
		body = append(body, "YouTube ("+s.YouTube.Account+"): "+s.YouTube.Title)
	}
	actions := []string{"Back"}
	if j.Status != queue.Done {
		actions = []string{"Cancel this post", "Back"}
		if j.Status == queue.Failed || j.Attempts > 0 {
			actions = []string{"Retry", "Cancel this post", "Back"}
		}
	}
	m.openDetail(itemDetail{title: jobLabel(j), facts: facts, body: strings.Join(body, "\n\n---\n\n"), actions: actions,
		do: func(a string) tea.Cmd {
			m.scr = scrMain
			if a == "Retry" {
				return m.retryJob(j)
			}
			return m.cancelJob(j)
		}})
}

func (m *app) cancelJob(j *queue.Job) tea.Cmd {
	yes := false
	return m.showForm("Cancel queued post", scrMain, func() tea.Cmd {
		if !yes {
			return nil
		}
		return m.queueEdit("removed "+jobLabel(j), func(s *queue.Store) error { return s.Remove(j.ID) })
	}, huh.NewGroup(huh.NewConfirm().Title("Remove this post from the queue?").
		Description(jobLabel(j)+"\n"+j.At.Local().Format("Mon Jan 02 15:04")).
		Affirmative("Remove").Negative("Keep").Value(&yes)))
}

func (m *app) retryJob(j *queue.Job) tea.Cmd {
	if j.Status == queue.Pending && j.Attempts == 0 {
		m.flash = "that one hasn't failed"
		return nil
	}
	return m.queueEdit("will retry "+jobLabel(j), func(s *queue.Store) error {
		return s.Edit(j.ID, func(j *queue.Job) error {
			j.Status, j.Attempts, j.NextTry = queue.Pending, 0, time.Time{}
			return nil
		})
	})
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
	return loadJobs
}

// specForm posts a JSON spec file, like "postr post FILE".
func (m *app) specForm() tea.Cmd {
	var file string
	now := false
	ctx := m.ctx
	return m.showForm("Post a spec file", scrMain, func() tea.Cmd {
		args := []string{expandHome(strings.TrimSpace(file))}
		if now {
			args = append([]string{"--now"}, args...)
		}
		return m.run("Posting "+filepath.Base(file), scrMain, func() error { return cmdPost(ctx, args) }, func() tea.Cmd { return loadJobs })
	}, huh.NewGroup(
		huh.NewInput().Title("Spec file").Description("JSON, as in postr post FILE (see the README)").Value(&file).Validate(validFile),
		huh.NewConfirm().Title("Ignore its time and post now?").Value(&now),
	))
}
