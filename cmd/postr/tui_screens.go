package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/nkapila6/postr/internal/post"
	"image/color"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
	"github.com/nkapila6/postr/internal/youtube"
)

// --- YouTube videos list ---

type videoItem struct{ v youtube.Video }

func (i videoItem) FilterValue() string { return i.v.Title + " " + i.v.ID }

// videoDelegate draws one row: status badge, length, views, title.
type videoDelegate struct {
	st  *styles
	top int64 // most views in the list, so the bars compare
	as  *feed.AccountStats
}

func (d videoDelegate) Height() int                         { return 1 }
func (d videoDelegate) Spacing() int                        { return 0 }
func (d videoDelegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }
func (d videoDelegate) Render(w io.Writer, m list.Model, index int, it list.Item) {
	v := it.(videoItem).v
	badge := d.badge(v)
	views := fmt.Sprintf("%7d", v.Views)
	title := v.Title
	room := m.Width() - 32 - barW - 6
	if room > 0 && len([]rune(title)) > room {
		title = string([]rune(title)[:room-1]) + "..."
	}
	bar := lipgloss.NewStyle().Foreground(d.st.ytC).Render(inlineBar(float64(v.Views), float64(d.top), barW))
	subs := "    "
	if d.as != nil {
		if n, ok := d.as.Subs[v.ID]; ok && n != 0 {
			subs = lipgloss.NewStyle().Foreground(d.st.okC).Render(fmt.Sprintf("%4s", signed(n)))
		}
	}
	line := fmt.Sprintf("%s %6s %s %s %s  %s", badge, clock(v.Seconds), d.st.muted.Render(views), bar, subs, title)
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

// videoTask reviews a change to the open video, then runs it.
func (m *app) videoTask(name string, facts []string, body string, files []string, work func() error) tea.Cmd {
	acc := m.yt.Account
	return m.review(review{
		title: name,
		facts: append([]string{m.fact("video", m.video.Title), m.fact("channel", acc)}, facts...),
		body:  body, back: scrDetail,
		send: func() tea.Cmd { return m.run(name, scrDetail, work, m.refresh) },
		dry: func(ctx context.Context) []check {
			out := []check{ytLoginCheck(ctx, acc)}
			for _, f := range files {
				out = append(out, fileCheck(f))
			}
			return out
		},
	})
}

func (m *app) videoAction(a string) tea.Cmd {
	yt, ctx, v := m.yt, m.ctx, m.video
	id := v.ID
	switch a {
	case "Edit title, description, tags":
		title, desc, tags := v.Title, v.Description, strings.Join(v.Tags, ", ")
		return m.showForm("Edit: "+v.Title, scrDetail, func() tea.Cmd {
			return m.videoTask("Save title, description, tags", []string{m.fact("new title", title), m.fact("tags", tags)}, desc, nil, func() error {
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
			return m.videoTask("Change visibility", []string{m.fact("visibility", v.Privacy+" -> "+p)}, "", nil, func() error {
				return yt.Update(ctx, id, func(_, st map[string]any) {
					st["privacyStatus"] = p
					delete(st, "publishAt")
				})
			})
		}, huh.NewGroup(huh.NewSelect[string]().Title("Visibility").
			Options(huh.NewOptions("public", "unlisted", "private")...).Value(&p)))
	case "Publish now":
		return m.videoTask("Publish now", []string{m.fact("visibility", v.Privacy+" -> public, right away")}, "", nil,
			func() error { return publishAt(ctx, yt, id, "") })
	case "Reschedule":
		when := "tomorrow 18:00"
		return m.showForm("Reschedule: "+v.Title, scrDetail, func() tea.Cmd {
			at, _ := whenOrNow(when)
			return m.videoTask("Reschedule", []string{m.fact("goes public", whenText(at))}, "", nil,
				func() error { return publishAt(ctx, yt, id, when) })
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
			f := expandHome(strings.TrimSpace(file))
			return m.videoTask("Add captions", []string{m.fact("file", filepath.Base(f)), m.fact("language", lang)}, "", []string{f}, func() error {
				return yt.AddCaptions(ctx, id, f, lang, "")
			})
		}, huh.NewGroup(
			huh.NewInput().Title(".srt or .vtt file").Value(&file).Validate(validFile),
			huh.NewInput().Title("Language").Value(&lang),
		))
	case "Set thumbnail":
		var file string
		return m.showForm("Thumbnail: "+v.Title, scrDetail, func() tea.Cmd {
			f := expandHome(strings.TrimSpace(file))
			return m.videoTask("Set thumbnail", []string{m.fact("image", filepath.Base(f))}, "", []string{f}, func() error {
				return yt.SetThumbnail(ctx, id, f)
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
			r := review{
				title: "Delete video", back: scrDetail,
				facts: []string{m.fact("video", v.Title), m.fact("channel", yt.Account), m.st.bad.Render("Deleted for good, there's no undo.")},
				send: func() tea.Cmd {
					return m.run("Deleting "+v.Title, scrMain, func() error { return yt.Delete(ctx, id) }, func() tea.Cmd {
						m.scr = scrMain
						return m.loadAcc(m.findAcct("youtube", yt.Account), true)
					})
				},
				dry: func(ctx context.Context) []check { return []check{ytLoginCheck(ctx, yt.Account)} },
			}
			return m.review(r)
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
		c := cs[pickI]
		return m.review(review{
			title: "Reply on YouTube", back: scrDetail, body: text,
			facts: []string{m.fact("to", c.Author), m.fact("their comment", oneLine(c.Text, 80)), m.fact("channel", yt.Account)},
			send: func() tea.Cmd {
				return m.run("Replying to "+c.Author, scrDetail, func() error { return yt.Reply(ctx, c.ID, text) }, nil)
			},
			dry: func(ctx context.Context) []check { return []check{ytLoginCheck(ctx, yt.Account)} },
		})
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
			return m.review(review{
				title: "Create playlist", back: scrMain,
				facts: []string{m.fact("title", newTitle), m.fact("visibility", newPriv), m.fact("channel", yt.Account)},
				send: func() tea.Cmd {
					return m.run("Creating playlist", scrMain, func() error {
						pid, err := yt.CreatePlaylist(ctx, newTitle, newPriv)
						if err == nil {
							fmt.Println("created", newTitle, "https://youtube.com/playlist?list="+pid)
						}
						return err
					}, nil)
				},
				dry: func(ctx context.Context) []check { return []check{ytLoginCheck(ctx, yt.Account)} },
			})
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
		target := "new playlist " + newTitle + " (" + newPriv + ")"
		for _, p := range pls {
			if p.ID == plID {
				target = p.Title
			}
		}
		return m.videoTask("Add to playlist", []string{m.fact("playlist", target)}, "", nil, func() error {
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

// specChecks are the dry-run checks for a post spec: logins, files, timing.
func specChecks(ctx context.Context, s *post.Spec, at *time.Time) []check {
	var out []check
	if err := s.Validate(); err != nil {
		out = append(out, bad("%v", err))
	}
	if g := s.Instagram; g != nil {
		out = append(out, loginCheck(ctx, "instagram", g.Account)...)
		for _, f := range append([]string{g.Media}, g.Carousel...) {
			if f != "" {
				out = append(out, fileCheck(f))
			}
		}
	}
	if l := s.LinkedIn; l != nil {
		out = append(out, loginCheck(ctx, "linkedin", or(l.Account, "default"))...)
		out = append(out, liTextChecks(or(l.Text, s.Text))...)
		if l.Media != "" {
			out = append(out, fileCheck(l.Media))
		}
	}
	if y := s.YouTube; y != nil {
		out = append(out, loginCheck(ctx, "youtube", y.Account)...)
	}
	out = append(out, dupeChecks(ctx, s, "")...)
	out = append(out, captionChecks(s)...)
	when := time.Now()
	if at != nil {
		when = *at
	}
	out = append(out, spacingChecks(s, when)...)
	return append(out, whenCheck(at))
}

// dupeChecks warns about posting the same thing twice, and about paused accounts.
func dupeChecks(ctx context.Context, s *post.Spec, skip string) []check {
	var out []check
	store, err := queue.Open()
	if err != nil {
		return nil
	}
	jobs, _ := store.List()
	for _, d := range liveDupes(ctx, jobs, s, skip) {
		out = append(out, warn("duplicate? %s", d))
	}
	paused, _ := queue.Paused()
	for _, a := range queue.SpecAccounts(s) {
		if since, ok := paused[a]; ok {
			out = append(out, warn("%s is paused since %s; this waits until you resume it", a, since.Local().Format("Mon Jan 02")))
		}
	}
	return out
}

// --- queue ---

type flashMsg string

func loadJobs() tea.Msg {
	store, err := queue.Open()
	if err != nil {
		return jobsMsg{nil, err}
	}
	jobs, err := store.List()
	// waiting posts soonest first, then what's finished, latest first
	sort.SliceStable(jobs, func(a, b int) bool {
		pa, pb := jobs[a].Status == queue.Pending, jobs[b].Status == queue.Pending
		if pa != pb {
			return pa
		}
		if pa {
			return jobs[a].At.Before(jobs[b].At)
		}
		return jobs[a].At.After(jobs[b].At)
	})
	return jobsMsg{jobs, err}
}

func jobState(j *queue.Job) string {
	switch {
	case j.Status == queue.Done:
		return "posted"
	case j.Status == queue.Draft:
		return "draft"
	case j.Status == queue.Failed && j.Duplicate:
		return "held"
	case j.Status == queue.Failed:
		return "failed"
	case j.Attempts > 0:
		return "retrying"
	}
	return "waiting"
}

func (m *app) viewQueue(mw, mh int) string {
	head := m.st.section.Render("Queue") + "  " + m.st.muted.Render("everything waiting, soonest first, then what's done. YouTube rows publish on their own")
	if ok, known := m.scheduler(); known && !ok {
		head += "\n" + m.st.warn.Render("The scheduler is off, so Instagram and LinkedIn here won't go out. Turn it on in Accounts (6, then i), or g to post what's due now.")
	}
	acct, st := m.qAcct, m.qState
	if acct == "" {
		acct = "all"
	}
	if st == "" {
		st = "all"
	}
	head += "\n" + m.st.muted.Render("account ") + m.st.accent.Render(acct) + m.st.muted.Render("  a to change   showing ") +
		m.st.accent.Render(st) + m.st.muted.Render("  s to change   e draft or back on schedule")
	qr := m.queueRows()
	if len(qr) == 0 {
		return head + "\n\n" + m.st.muted.Render("nothing here with these filters")
	}
	waiting := func(r qrow) bool { return r.vid != nil || r.job.Status == queue.Pending }
	// the day shows once, on its first post, so the table reads in groups
	rows := make([][]string, len(qr))
	last := ""
	for i, r := range qr {
		day := r.at.Local().Format("Mon Jan 02")
		if dayKey(r.at) == dayKey(time.Now()) {
			day = "today"
		} else if dayKey(r.at) == dayKey(time.Now().AddDate(0, 0, 1)) {
			day = "tomorrow"
		}
		if day == last && (i == 0 || waiting(qr[i-1]) == waiting(r)) {
			day = ""
		} else {
			last = day
		}
		if r.vid != nil {
			rows[i] = []string{" ", day, r.at.Local().Format("15:04"), rel(r.at), "on YouTube", "youtube", r.acc + ": " + r.vid.Title}
			continue
		}
		j := r.job
		mark, state := " ", jobState(j)
		if m.marked[j.ID] {
			mark = "●"
		}
		if j.Status == queue.Pending && j.Held(m.paused) {
			state = "paused"
		}
		rows[i] = []string{mark, day, j.At.Local().Format("15:04"), rel(j.At), state, strings.Join(j.Spec.Targets, ","), status.JobLabel(j)}
	}
	tw := mw - m.previewW(mw)
	table := m.rowsView([]string{"", "DAY", "TIME", "", "STATE", "TO", "POST"}, rows, tw, mh-6,
		func(r, c int) color.Color {
			switch c {
			case 0, 1:
				return m.st.accentC
			case 4:
				switch rows[r][4] {
				case "paused":
					return m.st.warnC
				case "on YouTube":
					return m.st.platformColor("youtube")
				}
				return m.stateColor(rows[r][4])
			case 5:
				return m.st.platformColor(strings.Split(rows[r][5], ",")[0])
			}
			return nil
		})
	sel := qr[min(m.sel[tabQueue], len(qr)-1)]
	out := head + "\n\n" + m.withPreview(table, m.thumbFor(qThumb(sel)), mw)
	if j := sel.job; j != nil && j.Status == queue.Failed && j.Duplicate {
		out += "\n" + m.st.warn.Render(oneLine(detail(j), mw-30)) + m.st.muted.Render("   t posts it anyway")
	} else if j != nil && len(j.Errors) > 0 {
		out += "\n" + m.st.bad.Render(oneLine(detail(j), mw-4))
	}
	return out
}

func qThumb(r qrow) string {
	if r.vid != nil {
		return r.vid.Thumbnail
	}
	return jobThumb(r.job)
}

func (m *app) keyQueue(key string) tea.Cmd {
	qr := m.queueRows()
	if m.moveSel(key, len(qr)) {
		return nil
	}
	var j *queue.Job
	if i := m.sel[tabQueue]; i < len(qr) {
		j = qr[i].job
		if j == nil && slices.Contains([]string{"x", "d", "delete", "t", "c", "p", "P"}, key) {
			m.flash = "YouTube publishes that one by itself. enter opens it, where you can change it"
			return nil
		}
	}
	if j != nil && j.ID == goingOut() && slices.Contains([]string{"x", "d", "delete", "t", "c", "e", "p"}, key) {
		m.flash = "that one is going out right now; it can change once it's done"
		return nil
	}
	switch key {
	case "enter":
		if i := m.sel[tabQueue]; i < len(qr) {
			m.openQRow(qr[i])
		}
	case "x", "d", "delete":
		if j != nil {
			return m.cancelMany()
		}
	case "t":
		if j != nil {
			return m.retryJob(j)
		}
	case "c":
		if j != nil && j.Status != queue.Done {
			return m.changeTime(j)
		}
	case "space":
		m.toggleMark()
	case "*":
		m.markAccount()
	case "U":
		m.marked = nil
	case "m":
		return m.moveForm()
	case "A":
		return m.alignForm()
	case "P":
		if j != nil && len(j.Accounts()) > 0 {
			return m.togglePause(j.Accounts()[0])
		}
	case "p":
		if j != nil {
			return m.postAgain(j)
		}
	case "g":
		return m.runDue()
	case "f":
		return m.specForm()
	case "e":
		if j != nil && j.Status != queue.Done {
			return m.toggleDraft(j, true)
		}
	case "a":
		m.cycleQAcct()
	case "s":
		m.cycleQState()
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
		body = append(body, "Instagram ("+s.Instagram.Account+"): "+media+"\n\n"+or(s.Instagram.Caption, s.Text))
	}
	if s.LinkedIn != nil {
		body = append(body, "LinkedIn ("+or(s.LinkedIn.Account, "default")+"): "+s.LinkedIn.Media+"\n\n"+or(s.LinkedIn.Text, s.Text))
	}
	if s.YouTube != nil {
		body = append(body, "YouTube ("+s.YouTube.Account+"): "+s.YouTube.Title)
	}
	m.openDetail(itemDetail{thumb: jobThumb(j), title: status.JobLabel(j), facts: facts, body: strings.Join(body, "\n\n---\n\n"), actions: jobActions(j),
		do: func(a string) tea.Cmd { return m.jobAction(j, a) }})
}

func (m *app) cancelJob(j *queue.Job) tea.Cmd {
	yes := false
	return m.showForm("Cancel queued post", scrMain, func() tea.Cmd {
		if !yes {
			return nil
		}
		return m.queueEdit("removed "+status.JobLabel(j), func(s *queue.Store) error { return s.Remove(j.ID) })
	}, huh.NewGroup(huh.NewConfirm().Title("Remove this post from the queue?").
		Description(status.JobLabel(j)+"\n"+j.At.Local().Format("Mon Jan 02 15:04")).
		Affirmative("Remove").Negative("Keep").Value(&yes)))
}

func (m *app) retryJob(j *queue.Job) tea.Cmd {
	if j.Status == queue.Pending && j.Attempts == 0 {
		m.flash = "that one hasn't failed"
		return nil
	}
	done := "will retry " + status.JobLabel(j)
	if j.Duplicate {
		done = "will post it anyway: " + status.JobLabel(j)
	}
	return m.queueEdit(done, func(s *queue.Store) error {
		return s.Edit(j.ID, func(j *queue.Job) error {
			j.Retry()
			return nil
		})
	})
}

func (m *app) queueEdit(done string, fn func(*queue.Store) error) tea.Cmd {
	store, err := queue.Open()
	var before []*queue.Job
	if err == nil {
		before, _ = store.List()
		err = fn(store)
	}
	if err != nil {
		return m.fail("Queue", err)
	}
	after, _ := store.List()
	if r := queue.Diff(done, before, after); r != nil {
		m.undoLast = r
		done += "   ctrl+z undoes"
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
		path := expandHome(strings.TrimSpace(file))
		spec, err := post.Load(path)
		if err != nil {
			return m.fail("Reading "+filepath.Base(path), err)
		}
		at := spec.At
		if now {
			at = nil
		}
		return m.review(review{
			title: "Post a spec file", back: scrMain,
			facts: []string{m.fact("file", filepath.Base(path)), m.fact("to", strings.Join(spec.Targets, ", ")), m.fact("when", whenText(at))},
			body:  spec.Text,
			send: func() tea.Cmd {
				return m.run("Posting "+filepath.Base(path), scrMain, func() error { return cmdPost(ctx, args) }, func() tea.Cmd { return loadJobs })
			},
			dry: func(ctx context.Context) []check { return specChecks(ctx, spec, at) },
		})
	}, huh.NewGroup(
		huh.NewInput().Title("Spec file").Description("JSON, as in postr post FILE (see the README)").Value(&file).Validate(validFile),
		huh.NewConfirm().Title("Ignore its time and post now?").Value(&now),
	))
}
