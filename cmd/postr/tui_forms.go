package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/progress"
	"github.com/nkapila6/postr/internal/youtube"
)

// --- forms ---

func (m *app) showForm(name string, back screen, onSubmit func() tea.Cmd, groups ...*huh.Group) tea.Cmd {
	mw, _ := m.mainSize()
	m.form = huh.NewForm(groups...).WithTheme(m.st.huh).WithWidth(min(mw-2, 90)).WithShowHelp(false)
	m.formName, m.formBack, m.onSubmit = name, back, onSubmit
	m.scr = scrForm
	return m.form.Init()
}

func (m *app) updateForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "esc" {
		m.scr, m.form = m.formBack, nil
		return m, nil
	}
	fm, cmd := m.form.Update(msg)
	if f, ok := fm.(*huh.Form); ok {
		m.form = f
	}
	switch m.form.State {
	case huh.StateCompleted:
		m.form = nil
		m.scr = m.formBack
		return m, m.onSubmit()
	case huh.StateAborted:
		m.form = nil
		m.scr = m.formBack
		return m, nil
	}
	return m, cmd
}

// --- tasks ---

// run does slow work off the UI goroutine. Whatever it prints lands in the log panel.
func (m *app) run(name string, back screen, work func() error, afterOK func() tea.Cmd) tea.Cmd {
	m.scr, m.task, m.running, m.taskErr = scrTask, name, true, nil
	m.taskBack, m.afterOK = back, afterOK
	m.logs = nil
	m.logView.SetContent("")
	return tea.Batch(m.spin.Tick, func() tea.Msg { return taskDoneMsg{work()} })
}

func (m *app) updateTask(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	if m.running {
		var cmd tea.Cmd
		m.logView, cmd = m.logView.Update(msg)
		return m, cmd
	}
	switch k.String() {
	case "enter", "esc", "q":
		m.scr = m.taskBack
		next := []tea.Cmd{loadHome(m.dir)}
		if m.taskErr == nil && m.afterOK != nil {
			next = append(next, m.afterOK())
		}
		return m, tea.Batch(next...)
	}
	var cmd tea.Cmd
	m.logView, cmd = m.logView.Update(msg)
	return m, cmd
}

func (m *app) viewTask() string {
	var status string
	switch {
	case m.running:
		status = m.spin.View() + " " + m.st.h1.Render(m.task)
		if bar := m.uploadBar(60); bar != "" {
			status += "\n\n" + bar
		}
	case m.taskErr != nil:
		mw, _ := m.mainSize()
		status = m.st.bad.Render("x ") + m.st.h1.Render(m.task) + "\n\n" + m.st.bad.Render(wrap(m.taskErr.Error(), max(30, mw-4)))
		if errors.Is(m.taskErr, oauth.ErrReauth) {
			status += "\n\n" + m.st.muted.Render("Log in again from a normal terminal, e.g.") + "\n  " + reauthHint(m)
		}
	default:
		status = m.st.ok.Render("done ") + m.st.h1.Render(m.task)
	}
	if len(m.logs) == 0 {
		return status
	}
	return status + "\n\n" + m.st.box.Render(m.logView.View())
}

// reauthHint guesses the auth command for whatever the task was talking to.
func reauthHint(m *app) string {
	t := strings.ToLower(m.task)
	switch {
	case strings.Contains(t, "instagram"):
		return "postr auth instagram --account NAME"
	case strings.Contains(t, "linkedin"):
		return "postr auth linkedin --account NAME"
	case m.yt != nil:
		return "postr auth youtube --account " + m.yt.Account
	}
	return "postr auth youtube|instagram|linkedin --account NAME"
}

func wrap(s string, n int) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		for len(line) > n {
			cut := strings.LastIndex(line[:n], " ")
			if cut <= 0 {
				cut = n
			}
			out = append(out, line[:cut])
			line = strings.TrimSpace(line[cut:])
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// --- validators ---

func validWhen(s string) error {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	_, err := folder.ParseWhen(s, time.Now())
	return err
}

func validFile(s string) error {
	s = expandHome(strings.TrimSpace(s))
	if s == "" {
		return errors.New("required")
	}
	if _, err := os.Stat(s); err != nil {
		return errors.New("no such file")
	}
	return nil
}

func validFiles(s string) error {
	fs := strings.Fields(s)
	if len(fs) == 0 {
		return errors.New("required")
	}
	for _, f := range fs {
		if err := validFile(f); err != nil {
			return fmt.Errorf("%s: %v", filepath.Base(f), err)
		}
	}
	return nil
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

func whenOrNow(s string) (*time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	return parseAt(s)
}

// --- schedule this folder ---

type cadence struct {
	label string
	every time.Duration
}

var cadences = []cadence{
	{"once a day", 24 * time.Hour},
	{"twice a day (every 12h)", 12 * time.Hour},
	{"three a day (every 8h)", 8 * time.Hour},
	{"every other day", 48 * time.Hour},
	{"twice a week", 84 * time.Hour},
	{"once a week", 7 * 24 * time.Hour},
	{"all now", 0},
}

func destLabel(d dest) string {
	switch d.Platform {
	case "youtube":
		accs, _ := youtube.Accounts()
		for _, a := range accs {
			if a.Name == d.Account {
				return "YouTube    " + d.Account + "  " + a.Channel
			}
		}
	case "instagram":
		accs, _ := instagram.Accounts()
		for _, a := range accs {
			if a.Name == d.Account {
				return "Instagram  " + d.Account + "  " + a.Username
			}
		}
	case "linkedin":
		accs, _ := linkedin.Accounts()
		for _, a := range accs {
			if a.Name == d.Account {
				return "LinkedIn   " + d.Account + "  " + or(a.Label, a.Author)
			}
		}
	}
	return d.short()
}

func (m *app) scheduleForm() tea.Cmd {
	all := allDests()
	if len(all) == 0 {
		m.flash = "log in first: postr auth youtube|instagram|linkedin --account NAME"
		return nil
	}
	if _, _, err := folder.Load(m.dir); err != nil {
		m.flash = "no videos in " + filepath.Base(m.dir) + ": cd to a folder with clips and an upload.md"
		return nil
	}
	var chosen []dest
	opts := make([]huh.Option[dest], len(all))
	for i, d := range all {
		opts[i] = huh.NewOption(destLabel(d), d)
	}
	return m.showForm("Schedule "+filepath.Base(m.dir), scrMain, func() tea.Cmd { return m.scheduleStep2(chosen) },
		huh.NewGroup(huh.NewMultiSelect[dest]().
			Title("Post this folder to").
			Description("space to toggle, enter when done").
			Options(opts...).Value(&chosen).Height(len(opts)+3).
			Validate(func(v []dest) error {
				if len(v) == 0 {
					return errors.New("pick at least one")
				}
				return nil
			})))
}

func (m *app) scheduleStep2(dests []dest) tea.Cmd {
	slots, src, err := planFolder(m.dir, dests, "")
	if err != nil {
		return m.fail("Reading "+filepath.Base(m.dir), err)
	}
	if len(slots) == 0 {
		m.flash = "nothing left to post from here for those accounts"
		return nil
	}
	hasYT := false
	for _, d := range dests {
		hasYT = hasYT || d.Platform == "youtube"
	}

	var picked []int
	vopts := make([]huh.Option[int], len(slots))
	mw, _ := m.mainSize()
	nameW := 0
	for _, s := range slots {
		nameW = max(nameW, len(filepath.Base(s.Item.File)))
	}
	room := min(mw-2, 90) - nameW - 10
	for i, s := range slots {
		t := s.Item.Title
		if t == "" {
			t, _, _ = strings.Cut(s.Item.Caption(), "\n")
		}
		if rs := []rune(t); room > 8 && len(rs) > room {
			t = string(rs[:room-3]) + "..."
		}
		vopts[i] = huh.NewOption(fmt.Sprintf("%-*s %s", nameW, filepath.Base(s.Item.File), t), i).Selected(true)
		picked = append(picked, i)
	}
	ci, start, privacy := 0, "tomorrow 18:00", "public"
	copts := make([]huh.Option[int], len(cadences))
	for i, c := range cadences {
		copts[i] = huh.NewOption(c.label, i)
	}
	_, mh := m.mainSize()

	return m.showForm(fmt.Sprintf("Schedule %s  (%d to post, text from %s)", filepath.Base(m.dir), len(slots), src), scrMain,
		func() tea.Cmd {
			var keep []slot
			for _, i := range picked {
				keep = append(keep, slots[i])
			}
			times := folder.Slots(time.Now(), 0, len(keep)) // all now
			m.schedNote = ""
			if cadences[ci].every > 0 {
				// the cache only: the lists are loaded already, and this runs in Update
				times, m.schedNote, _ = slotTimes(m.ctx, start, cadences[ci].every, keep, false)
			}
			for i := range keep {
				keep[i].At = times[i]
				keep[i].Item.Privacy = privacy
			}
			m.slots = keep
			return m.review(m.scheduleReview(keep))
		},
		huh.NewGroup(huh.NewMultiSelect[int]().Title("Which videos").Options(vopts...).Value(&picked).
			Height(min(len(vopts)+2, max(6, mh-8))).
			Validate(func(v []int) error {
				if len(v) == 0 {
					return errors.New("pick at least one")
				}
				return nil
			})),
		huh.NewGroup(
			huh.NewSelect[int]().Title("How often").Options(copts...).Value(&ci),
		),
		huh.NewGroup(
			huh.NewInput().Title("First one goes out").Description(`"tomorrow 18:00", "2026-12-20 18:00", or "best" for the hours your posts do best at`).
				Value(&start).Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New("required")
				}
				if isBest(s) {
					return nil
				}
				return validWhen(s)
			}),
		).WithHideFunc(func() bool { return cadences[ci].every == 0 }),
		huh.NewGroup(
			huh.NewSelect[string]().Title("YouTube visibility when it goes out").
				Options(huh.NewOptions("public", "unlisted", "private")...).Value(&privacy),
		).WithHide(!hasYT),
	)
}

func (m *app) viewPreview(mw int) string {
	var rows [][]string
	yt, other := false, false
	for _, s := range m.slots {
		when := s.At.Format("Mon Jan 02 15:04")
		if !s.At.After(time.Now().Add(time.Minute)) {
			when = "now"
		}
		var to []string
		for _, d := range s.Dests {
			to = append(to, d.short())
			yt = yt || d.Platform == "youtube"
			other = other || d.Platform != "youtube"
		}
		title := s.Item.Title
		if title == "" {
			title, _, _ = strings.Cut(s.Item.Caption(), "\n")
		}
		if len([]rune(title)) > 50 {
			title = string([]rune(title)[:49]) + "..."
		}
		rows = append(rows, []string{when, strings.Join(to, " "), title})
	}
	var b strings.Builder
	b.WriteString(m.st.h1.Render(fmt.Sprintf("%d posts", len(m.slots))) + "\n")
	if yt {
		b.WriteString(m.st.muted.Render("YouTube uploads now and goes public at each time by itself.") + "\n")
	}
	if other {
		b.WriteString(m.st.muted.Render("Instagram and LinkedIn wait in the queue; the scheduler posts them while this Mac is on.") + "\n")
		if ok, known := m.scheduler(); known && !ok {
			b.WriteString(m.st.warn.Render("The scheduler isn't running yet. Afterwards, run: postr daemon install") + "\n")
		}
	}
	_, mh := m.mainSize()
	if fit := mh - 18; len(rows) > fit && fit > 2 { // leaves room for the dry-run results
		more := len(rows) - fit + 1
		rows = append(rows[:fit-1], []string{"", "", fmt.Sprintf("...and %d more, last one %s", more, rows[len(rows)-1][0])})
	}
	b.WriteString("\n" + m.table([]string{"WHEN", "TO", "TITLE"}, rows, mw))
	return b.String()
}

func (m *app) scheduleReview(slots []slot) review {
	dir := m.dir
	return review{
		title: "Schedule " + filepath.Base(dir),
		view:  m.viewPreview,
		back:  scrMain,
		edit:  m.scheduleForm,
		send: func() tea.Cmd {
			return m.run(fmt.Sprintf("Scheduling %d posts", len(slots)), scrMain,
				func() error { return runSlots(m.ctx, dir, slots) }, nil)
		},
		dry: func(ctx context.Context) []check {
			var out []check
			if m.schedNote != "" {
				out = append(out, ok("%s", m.schedNote))
			}
			seen := map[dest]bool{}
			missing := 0
			for _, s := range slots {
				if s.Item.Path == "" {
					missing++
				}
				for _, d := range s.Dests {
					if !seen[d] {
						seen[d] = true
						out = append(out, loginCheck(ctx, d.Platform, d.Account)...)
					}
				}
			}
			for _, d := range slotDupes(ctx, slots) {
				out = append(out, warn("duplicate? %s", d))
			}
			out = append(out, slotNotes(slots)...)
			if missing > 0 {
				out = append(out, bad("%d of %d video files not found next to the upload.md", missing, len(slots)))
			} else {
				out = append(out, ok("all %d video files found", len(slots)))
			}
			return out
		},
	}
}

// --- one-off posts ---

func accountSelect[T any](title string, names []string, labels []string, v *string) huh.Field {
	opts := make([]huh.Option[string], len(names))
	for i, n := range names {
		opts[i] = huh.NewOption(labels[i], n)
	}
	return huh.NewSelect[string]().Title(title).Options(opts...).Value(v)
}

func (m *app) igForm(pre string) tea.Cmd {
	accs, _ := instagram.Accounts()
	if len(accs) == 0 {
		m.flash = "no Instagram login yet: postr auth instagram --account NAME"
		return nil
	}
	var names, labels []string
	for _, a := range accs {
		names, labels = append(names, a.Name), append(labels, a.Name+"  "+a.Username)
	}
	acc, files, caption, collab, when := or(pre, names[0]), "", "", "", ""
	var show func() tea.Cmd
	show = func() tea.Cmd {
		return m.showForm("Post to Instagram", scrMain, func() tea.Cmd {
			g := &post.InstagramOpts{Account: acc, Caption: strings.TrimSpace(caption), Collaborators: usernames(collab)}
			paths := strings.Fields(files)
			for i := range paths {
				paths[i] = expandHome(paths[i])
			}
			if len(paths) > 1 {
				g.Carousel = paths
			} else {
				g.Media = paths[0]
			}
			s := &post.Spec{Targets: []string{"instagram"}, Instagram: g}
			var err error
			if s.At, err = whenOrNow(when); err != nil {
				return m.fail("Instagram post", err)
			}
			if err := s.Validate(); err != nil {
				return m.fail("Instagram post", err)
			}
			kind := "post"
			if len(paths) > 1 {
				kind = fmt.Sprintf("carousel of %d", len(paths))
			} else if post.MediaKind(paths[0]) == "video" {
				kind = "Reel"
			}
			facts := []string{m.fact("account", acc), m.fact("type", kind), m.fact("when", whenText(s.At)),
				m.fact("files", strings.Join(baseNames(paths), ", "))}
			if len(g.Collaborators) > 0 {
				facts = append(facts, m.fact("collabs", "@"+strings.Join(g.Collaborators, ", @")))
			}
			return m.review(review{
				title: "Post to Instagram", facts: facts, body: g.Caption, spec: s, back: scrMain, edit: show,
				send: func() tea.Cmd {
					return m.run("Posting to Instagram "+acc, scrMain, func() error { return submit(m.ctx, s) }, func() tea.Cmd {
						return tea.Batch(loadJobs, m.loadAcc(m.findAcct("instagram", acc), true))
					})
				},
				dry: func(ctx context.Context) []check {
					out := igLoginCheck(ctx, acc)
					for _, p := range paths {
						out = append(out, fileCheck(p))
					}
					if n := strings.Count(g.Caption, "#"); n > 30 {
						out = append(out, bad("%d hashtags, Instagram allows 30", n))
					}
					return append(out, whenCheck(s.At))
				},
			})
		},
			huh.NewGroup(
				accountSelect[string]("Account", names, labels, &acc),
				huh.NewInput().Title("File").Description("a video posts as a Reel; several files (space separated) make a carousel").
					Value(&files).Validate(validFiles),
				huh.NewText().Title("Caption").Lines(7).CharLimit(2200).Value(&caption),
				huh.NewInput().Title("Collaborators").Description("up to 3 usernames, comma separated (optional)").Value(&collab).
					Validate(func(s string) error {
						if len(usernames(s)) > 3 {
							return errors.New("3 at most")
						}
						return nil
					}),
				huh.NewInput().Title("When").Description(`empty for now, or e.g. "tomorrow 18:00"`).Value(&when).Validate(validWhen),
			))
	}
	return show()
}

func baseNames(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = filepath.Base(p)
	}
	return out
}

func (m *app) liForm(pre string) tea.Cmd {
	accs, _ := linkedin.Accounts()
	if len(accs) == 0 {
		m.flash = "no LinkedIn login yet: postr auth linkedin --account me"
		return nil
	}
	var names, labels []string
	for _, a := range accs {
		names, labels = append(names, a.Name), append(labels, a.Name+"  "+or(a.Label, a.Author))
	}
	acc, text, media, when := or(pre, names[0]), "", "", ""
	var show func() tea.Cmd
	show = func() tea.Cmd {
		return m.showForm("Post to LinkedIn", scrMain, func() tea.Cmd {
			l := &post.LinkedInOpts{Account: acc, Text: strings.TrimSpace(text), Visibility: "PUBLIC", Media: expandHome(strings.TrimSpace(media))}
			s := &post.Spec{Targets: []string{"linkedin"}, LinkedIn: l}
			var err error
			if s.At, err = whenOrNow(when); err != nil {
				return m.fail("LinkedIn post", err)
			}
			if err := s.Validate(); err != nil {
				return m.fail("LinkedIn post", err)
			}
			facts := []string{m.fact("as", acc), m.fact("when", whenText(s.At)), m.fact("visible to", "anyone (public)")}
			if l.Media != "" {
				facts = append(facts, m.fact("media", filepath.Base(l.Media)))
			}
			return m.review(review{
				title: "Post to LinkedIn", facts: facts, body: l.Text, spec: s, back: scrMain, edit: show,
				send: func() tea.Cmd {
					return m.run("Posting to LinkedIn as "+acc, scrMain, func() error { return submit(m.ctx, s) }, func() tea.Cmd {
						return tea.Batch(loadJobs, m.loadAcc(m.findAcct("linkedin", acc), true))
					})
				},
				dry: func(ctx context.Context) []check {
					out := []check{liLoginCheck(ctx, acc)}
					out = append(out, liTextChecks(l.Text)...)
					if l.Media != "" {
						out = append(out, fileCheck(l.Media))
					}
					return append(out, whenCheck(s.At))
				},
			})
		},
			huh.NewGroup(
				accountSelect[string]("Post as", names, labels, &acc),
				huh.NewText().Title("Text").Description("tag with @[Name](urn:li:organization:ID)").Lines(8).CharLimit(3000).Value(&text),
				huh.NewInput().Title("Image or video").Description("optional").Value(&media).
					Validate(func(s string) error {
						if strings.TrimSpace(s) == "" {
							return nil
						}
						return validFile(s)
					}),
				huh.NewInput().Title("When").Description(`empty for now, or e.g. "tomorrow 09:00"`).Value(&when).Validate(validWhen),
			))
	}
	return show()
}

// withYT runs next with a YouTube channel picked: the YouTube tab's one,
// or a choice when there are several.
func (m *app) withYT(next func() tea.Cmd) tea.Cmd {
	if m.yt != nil && m.tab == tabYT {
		return next()
	}
	accs := m.platformAccounts("youtube")
	switch len(accs) {
	case 0:
		m.flash = "no YouTube channel yet: Accounts (6), then a"
		return nil
	case 1:
		c, err := m.ytClient(accs[0].name)
		if err != nil {
			return m.fail("Opening YouTube", err)
		}
		m.yt = c
		return next()
	}
	var names, labels []string
	for _, a := range accs {
		names, labels = append(names, a.name), append(labels, a.name+"  "+a.who)
	}
	acc := m.curAcc("youtube")
	return m.showForm("YouTube channel", scrMain, func() tea.Cmd {
		c, err := m.ytClient(acc)
		if err != nil {
			return m.fail("Opening YouTube", err)
		}
		m.yt = c
		return next()
	}, huh.NewGroup(accountSelect[string]("Which channel", names, labels, &acc)))
}

func (m *app) uploadForm() tea.Cmd {
	return m.withYT(func() tea.Cmd {
		var file, title, desc, tags, when string
		privacy := "public"
		yt := m.yt
		var show func() tea.Cmd
		show = func() tea.Cmd {
			return m.showForm("Upload to YouTube: "+yt.Account, scrMain, func() tea.Cmd {
				p := expandHome(strings.TrimSpace(file))
				it := folder.Item{File: p, Path: p, Title: title, Description: strings.TrimSpace(desc),
					Tags: splitTags(tags), Privacy: privacy}
				at := time.Now()
				w, _ := whenOrNow(when)
				if w != nil {
					at = *w
				}
				vis := privacy
				if w != nil && time.Until(*w) > time.Minute {
					vis = "private until " + w.Format("Mon Jan 02 15:04") + ", then " + privacy
				}
				body := it.Description
				if len(it.Tags) > 0 {
					body += "\n\ntags: " + strings.Join(it.Tags, ", ")
				}
				return m.review(review{
					title: "Upload to YouTube",
					facts: []string{m.fact("channel", yt.Account), m.fact("file", filepath.Base(p)), m.fact("title", it.Title),
						m.fact("visibility", vis)},
					body: body, back: scrMain, edit: show,
					spec: &post.Spec{Targets: []string{"youtube"}, YouTube: &post.YouTubeOpts{Title: it.Title, Media: p, Account: yt.Account}},
					send: func() tea.Cmd {
						return m.run("Uploading "+filepath.Base(p), scrMain, func() error {
							res, err := uploadItem(m.ctx, yt, it, at)
							if err == nil {
								fmt.Println(res.URL)
							}
							return err
						}, func() tea.Cmd { return m.loadAcc(m.findAcct("youtube", yt.Account), true) })
					},
					dry: func(ctx context.Context) []check {
						out := []check{ytLoginCheck(ctx, yt.Account), fileCheck(p)}
						if n := len([]rune(it.Title)); n > 100 {
							out = append(out, bad("title is %d characters, YouTube allows 100", n))
						}
						return out
					},
				})
			},
				huh.NewGroup(
					huh.NewInput().Title("Video file").Value(&file).Validate(validFile),
					huh.NewInput().Title("Title").CharLimit(100).Value(&title).Validate(func(s string) error {
						if strings.TrimSpace(s) == "" {
							return errors.New("required")
						}
						return nil
					}),
					huh.NewText().Title("Description").Lines(6).CharLimit(5000).Value(&desc),
					huh.NewInput().Title("Tags").Description("comma separated").Value(&tags),
					huh.NewSelect[string]().Title("Visibility").Options(huh.NewOptions("public", "unlisted", "private")...).Value(&privacy),
					huh.NewInput().Title("When").Description(`empty for now, or e.g. "tomorrow 18:00"`).Value(&when).Validate(validWhen),
				))
		}
		return show()
	})
}

// uploadBar shows the upload in flight: a bar, how much, how fast, how long.
func (m *app) uploadBar(w int) string {
	p, ok := progress.Get()
	if !ok || p.Total == 0 {
		return ""
	}
	w = min(50, max(10, w))
	pct := float64(p.Done) / float64(p.Total)
	el := time.Since(p.Start).Seconds()
	line := fmt.Sprintf("%3.0f%%  %.1f of %.1f MB", pct*100, float64(p.Done)/1e6, float64(p.Total)/1e6)
	if el > 1 && p.Done > 0 {
		rate := float64(p.Done) / el
		left := time.Duration(float64(p.Total-p.Done)/rate) * time.Second
		line += fmt.Sprintf("   %.1f MB/s", rate/1e6)
		if p.Done < p.Total {
			line += "   about " + left.Round(time.Second).String() + " left"
		} else {
			line += "   waiting for the platform to process it"
		}
	}
	return m.st.muted.Render(p.Label) + "\n" + progressBar(int(p.Done/1024), int(p.Total/1024), w, m.st.accentC, m.st.lineC) + "\n" + m.st.muted.Render(line)
}
