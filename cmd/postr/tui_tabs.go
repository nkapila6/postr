package main

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"strings"
	"time"
	"tuios.dev/plot"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/nkapila6/postr/internal/cache"
	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/youtube"
)

// --- loading ---

// loadAll fetches every account's posts that aren't cached yet (or all, with force).
func (m *app) loadAll(force bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, a := range m.home.accounts {
		cmds = append(cmds, m.loadAcc(a, force))
	}
	return tea.Batch(cmds...)
}

func (m *app) loadTab(force bool) tea.Cmd {
	p := tabPlatform(m.tab)
	if p == "" {
		if m.tab == tabHome {
			return m.loadAll(force)
		}
		return nil
	}
	a, ok := m.curAcct(p)
	if !ok {
		return nil
	}
	return m.loadAcc(a, force)
}

func (m *app) loadAcc(a acct, force bool) tea.Cmd {
	key := a.platform + ":" + a.name
	if m.loading[key] {
		return nil
	}
	if !force {
		switch a.platform {
		case "youtube":
			if _, ok := m.ytVids[a.name]; ok || m.errs[key] != nil {
				return nil
			}
		case "instagram":
			if _, ok := m.igMedia[a.name]; ok || m.errs[key] != nil {
				return nil
			}
		case "linkedin":
			if _, ok := m.liRows[a.name]; ok {
				return nil
			}
		}
	}
	m.loading[key] = true
	ctx := m.ctx
	switch a.platform {
	case "youtube":
		c, err := m.ytClient(a.name)
		if err != nil {
			return func() tea.Msg { return ytLoaded{acc: a.name, err: err} }
		}
		return func() tea.Msg {
			var vids []youtube.Video
			if !force && cache.Get("yt-list-"+a.name, cache.ListTTL, &vids) {
				return ytLoaded{a.name, vids, nil}
			}
			vids, err := c.List(ctx, 50)
			if err == nil {
				cache.Set("yt-list-"+a.name, vids)
			}
			return ytLoaded{a.name, vids, err}
		}
	case "instagram":
		return func() tea.Msg {
			var hit igCached
			if !force && cache.Get("ig-list-"+a.name, cache.ListTTL, &hit) {
				return igLoaded{a.name, hit.Media, hit.Used, hit.Total, nil}
			}
			c, err := instagram.Open(a.name)
			if err != nil {
				return igLoaded{acc: a.name, err: err}
			}
			media, err := c.List(ctx, 25)
			if err != nil {
				return igLoaded{acc: a.name, err: err}
			}
			used, total, _ := c.Quota(ctx)
			cache.Set("ig-list-"+a.name, igCached{media, used, total})
			return igLoaded{a.name, media, used, total, nil}
		}
	case "linkedin":
		return func() tea.Msg { return loadLinkedIn(ctx, a) }
	}
	return nil
}

// ytClient opens (once) the client for a channel.
func (m *app) ytClient(acc string) (*youtube.Client, error) {
	if c, ok := m.ytC[acc]; ok {
		return c, nil
	}
	c, err := youtube.Open(acc)
	if err != nil {
		return nil, err
	}
	m.ytC[acc] = c
	return c, nil
}

// status line for an account that's loading or failed
func (m *app) loadState(p, acc string) string {
	key := p + ":" + acc
	if m.loading[key] {
		return m.spin.View() + m.st.muted.Render(" loading")
	}
	if err := m.errs[key]; err != nil {
		if errors.Is(err, oauth.ErrReauth) {
			return m.st.bad.Render("login expired") + m.st.muted.Render(": Accounts (6), pick it, enter to log in again")
		}
		return m.st.bad.Render("couldn't load: ") + m.st.muted.Render(oneLine(err.Error(), 90))
	}
	return ""
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-3]) + "..."
	}
	return s
}

// rel is a short "in 3h" / "2d ago" next to a date.
func rel(t time.Time) string {
	d := time.Until(t)
	future := d > 0
	if !future {
		d = -d
	}
	var s string
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		s = fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		s = fmt.Sprintf("%dh", int(d.Hours()))
	default:
		s = fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	if future {
		return "in " + s
	}
	return s + " ago"
}

func when(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return fmt.Sprintf("%-7s %s", rel(t), t.Local().Format("Jan 02 15:04"))
}

// rowsView draws a table that scrolls to keep the selected row visible.
func (m *app) rowsView(headers []string, rows [][]string, mw, height int, col func(r, c int) color.Color) string {
	sel := m.sel[m.tab]
	if sel >= len(rows) {
		sel = max(0, len(rows)-1)
		m.sel[m.tab] = sel
	}
	fit := max(1, height-4)
	start := 0
	if sel >= fit {
		start = sel - fit + 1
	}
	end := min(len(rows), start+fit)
	o := tableOpts{sel: sel - start}
	if col != nil {
		o.color = func(r, c int) color.Color { return col(r+start, c) }
	}
	out := m.table(headers, rows[start:end], mw, o)
	m.anchor("rows", out)
	m.rowStart, m.rowN = start, end-start
	if len(rows) > fit {
		out += "\n" + m.st.muted.Render(fmt.Sprintf(" %d-%d of %d", start+1, end, len(rows)))
	}
	return out
}

// --- YouTube ---

var ytViews = []string{"all videos", "scheduled", "shorts"}

func (m *app) setVideos() {
	acc := m.curAcc("youtube")
	if acc == "" {
		return
	}
	if c, err := m.ytClient(acc); err == nil {
		m.yt = c
	}
	var items []list.Item
	for _, v := range m.ytVids[acc] {
		if (m.vview == 1 && !v.Scheduled()) || (m.vview == 2 && !v.Short()) {
			continue
		}
		items = append(items, videoItem{v})
	}
	mw, mh := m.mainSize()
	idx := m.vlist.Index()
	var top int64
	for _, v := range m.ytVids[acc] {
		top = max(top, v.Views)
	}
	m.vlist = list.New(items, videoDelegate{st: &m.st, top: top, as: &m.astats}, mw-m.previewW(mw), mh-2)
	m.vlist.SetShowTitle(false)
	m.vlist.SetShowHelp(false)
	m.vlist.SetStatusBarItemName("video", "videos")
	m.vlist.KeyMap.Quit.SetEnabled(false)
	if idx < len(items) {
		m.vlist.Select(idx)
	}
}

func (m *app) viewYT(mw, mh int) string {
	acc := m.curAcc("youtube")
	if acc == "" {
		return m.st.muted.Render("No YouTube channel yet. Add one in Accounts (6), press a.")
	}
	a, _ := m.curAcct("youtube")
	vids := m.ytVids[acc]
	var views, likes int64
	sched := 0
	for _, v := range vids {
		views, likes = views+v.Views, likes+v.Likes
		if v.Scheduled() {
			sched++
		}
	}
	head := m.st.dot("youtube") + " " + m.st.h1.Render(a.who) + m.st.muted.Render(fmt.Sprintf(
		"   %d videos  %d scheduled  %d views  %d likes   showing: ", len(vids), sched, views, likes)) +
		m.st.accent.Render(ytViews[m.vview])
	if s := m.loadState("youtube", acc); s != "" {
		head += "   " + s
	}
	pic := ""
	if it, ok := m.vlist.SelectedItem().(videoItem); ok {
		pic = m.thumbFor(it.v.Thumbnail)
	}
	lv := m.vlist.View()
	m.anchor("ytlist", lv)
	return head + "\n\n" + m.withPreview(lv, pic, mw)
}

func (m *app) updateYT(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && m.vlist.FilterState() != list.Filtering {
		acc := m.curAcc("youtube")
		switch k.String() {
		case "enter":
			if it, ok := m.vlist.SelectedItem().(videoItem); ok {
				m.openVideo(it.v)
			}
			return m, nil
		case "v":
			m.vview = (m.vview + 1) % len(ytViews)
			m.setVideos()
			return m, nil
		case "u":
			return m, m.uploadForm()
		case "s":
			vids := m.ytVids[acc]
			return m, m.run("Stats for "+acc, scrMain, func() error { return printStats(vids) }, nil)
		case "p":
			if m.yt == nil {
				return m, nil
			}
			yt, ctx := m.yt, m.ctx
			m.plBrowse = true
			return m, func() tea.Msg {
				pls, err := yt.Playlists(ctx)
				return playlistsMsg{pls, err}
			}
		}
	}
	var cmd tea.Cmd
	m.vlist, cmd = m.vlist.Update(msg)
	return m, cmd
}

// openVideo shows one video with everything you can do to it.
func (m *app) openVideo(v youtube.Video) {
	m.video = v
	facts := []string{videoDelegate{st: &m.st}.badge(v) + " " + m.st.muted.Render(v.URL())}
	line := fmt.Sprintf("%s long   %d views   %d likes   %d comments", clock(v.Seconds), v.Views, v.Likes, v.Comments)
	if n, ok := m.astats.Subs[v.ID]; ok {
		line += fmt.Sprintf("   %s subscribers", signed(n))
	}
	if v.Scheduled() {
		if t, err := time.Parse(time.RFC3339, v.PublishAt); err == nil {
			line = "goes public " + when(t) + "   " + line
		}
	} else if t, err := time.Parse(time.RFC3339, v.Published); err == nil {
		line = "uploaded " + when(t) + "   " + line
	}
	facts = append(facts, m.st.muted.Render(line))
	body := v.Description
	if len(v.Tags) > 0 {
		body += "\n\ntags: " + strings.Join(v.Tags, ", ")
	}
	if !v.Scheduled() {
		facts = append(facts, m.growth("youtube", v.ID, "views")...)
		facts = append(facts, m.retentionFacts(v)...)
	}
	m.openDetail(itemDetail{thumb: v.Thumbnail, title: v.Title, facts: facts, body: body, actions: videoActions, do: m.videoAction})
}

// --- Instagram ---

func (m *app) viewIG(mw, mh int) string {
	a, ok := m.curAcct("instagram")
	if !ok {
		return m.st.muted.Render("No Instagram account yet. Add one in Accounts (6), press a.")
	}
	q := m.igQuota[a.name]
	head := m.st.dot("instagram") + " " + m.st.h1.Render(a.who) + m.st.muted.Render("   login "+a.login)
	if q[1] > 0 {
		g := plot.Gauge{Value: float64(q[0]), Max: float64(q[1]), Role: plot.Series3, Label: fmt.Sprintf("%d/%d", q[0], q[1])}
		if float64(q[0]) >= 0.8*float64(q[1]) {
			g.Role = plot.Warning
		}
		head += m.st.muted.Render("   posts used in 24h ") + m.draw(g.Draw(22, 1, chartMode))
	}
	if s := m.loadState("instagram", a.name); s != "" {
		head += "   " + s
	}
	media := m.igMedia[a.name]
	qd := m.queuedFor("instagram", a.name)
	if len(qd) > 0 {
		head += m.st.muted.Render(fmt.Sprintf("   %d queued in postr", len(qd)))
	}
	if len(media)+len(qd) == 0 {
		return head + "\n\n" + m.st.muted.Render("No posts to show. n to post one.")
	}
	var rows [][]string
	for _, j := range qd {
		rows = append(rows, []string{when(j.At), jobState(j), "", "", oneLine(jobText(j, "instagram"), 200)})
	}
	var topLikes int64
	for _, x := range media {
		topLikes = max(topLikes, x.Likes)
	}
	for _, x := range media {
		t, _ := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp)
		kind := strings.ToLower(or(x.Product, x.Type))
		rows = append(rows, []string{when(t), kind, fmt.Sprintf("%4d %s", x.Likes, inlineBar(float64(x.Likes), float64(topLikes), barW)), fmt.Sprint(x.Comments), oneLine(x.Caption, 200)})
	}
	tw := mw - m.previewW(mw)
	table := m.rowsView([]string{"WHEN", "TYPE", "LIKES", "COMMENTS", "CAPTION"}, rows, tw, mh-2,
		func(r, c int) color.Color {
			if r < len(qd) && (c == 0 || c == 1) {
				return m.stateColor(jobState(qd[r]))
			}
			if c == 1 || c == 2 {
				return m.st.igC
			}
			return nil
		})
	pic := ""
	if i := m.sel[tabIG]; i < len(qd) {
		pic = m.thumbFor(jobThumb(qd[i]))
	} else if i-len(qd) < len(media) {
		pic = m.thumbFor(media[i-len(qd)].Preview())
	}
	return head + "\n\n" + m.withPreview(table, pic, mw)
}

func (m *app) keyIG(key string) tea.Cmd {
	a, ok := m.curAcct("instagram")
	if !ok {
		return nil
	}
	media := m.igMedia[a.name]
	qd := m.queuedFor("instagram", a.name)
	if m.moveSel(key, len(qd)+len(media)) {
		return nil
	}
	switch key {
	case "n":
		return m.igForm(a.name)
	case "enter":
		if i := m.sel[tabIG]; i < len(qd) {
			m.jobDetail(qd[i])
		} else if i-len(qd) < len(media) {
			m.igDetail(a, media[i-len(qd)])
		}
	}
	return nil
}

func (m *app) igDetail(a acct, x instagram.Media) {
	t, _ := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp)
	first, _, _ := strings.Cut(x.Caption, "\n")
	m.openDetail(itemDetail{
		thumb: x.Preview(),
		title: oneLine(or(first, "Instagram post"), 80),
		facts: append([]string{
			m.st.dot("instagram") + " " + a.who + m.st.muted.Render("   "+strings.ToLower(or(x.Product, x.Type))+"   posted "+when(t)),
			m.st.muted.Render(fmt.Sprintf("%d likes   %d comments   ", x.Likes, x.Comments)) + x.Permalink,
		}, m.growth("instagram", x.ID, "likes")...),
		body:    x.Caption,
		actions: []string{"Back"},
		do:      func(string) tea.Cmd { return nil },
	})
}

// --- LinkedIn ---

type liRow struct {
	at              time.Time
	text, id, url   string
	fromPage, local bool
}

func loadLinkedIn(ctx context.Context, a acct) tea.Msg {
	var rows []liRow
	seen := map[string]bool{}
	hist, _ := history.List("linkedin")
	for _, e := range hist {
		if e.Account == a.name || (e.Account == "default" && len(linkedinAccountsSafe()) == 1) {
			rows = append(rows, liRow{at: e.At, text: e.Text, id: e.ID, url: e.URL, local: true})
			seen[e.ID] = true
		}
	}
	note := "LinkedIn doesn't let apps read your profile's posts, so this lists what postr posted."
	if a.page {
		note = ""
		c, err := liClient(linkedin.ProfileName(a.name))
		if err == nil {
			var posts []linkedin.Post
			posts, err = c.Posts(ctx, a.urn, 30)
			for _, p := range posts {
				if seen[p.ID] {
					continue
				}
				rows = append(rows, liRow{at: p.Published, text: p.Text, id: p.ID,
					url: "https://www.linkedin.com/feed/update/" + p.ID, fromPage: true})
			}
		}
		if err != nil {
			note = "Couldn't read the page's posts (" + oneLine(err.Error(), 80) + "); showing what postr posted."
		}
	}
	sortRows(rows)
	return liLoaded{a.name, rows, note}
}

func linkedinAccountsSafe() []linkedin.Account {
	accs, _ := linkedin.Accounts()
	return accs
}

func sortRows(rows []liRow) {
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0 && rows[j].at.After(rows[j-1].at); j-- {
			rows[j], rows[j-1] = rows[j-1], rows[j]
		}
	}
}

func (m *app) viewLI(mw, mh int) string {
	a, ok := m.curAcct("linkedin")
	if !ok {
		return m.st.muted.Render("No LinkedIn account yet. Add one in Accounts (6), press a.")
	}
	kind := "profile"
	if a.page {
		kind = "company page"
	}
	head := m.st.dot("linkedin") + " " + m.st.h1.Render(a.who) + m.st.muted.Render("   "+kind+"   login "+a.login)
	if m.loading["linkedin:"+a.name] {
		head += "   " + m.spin.View() + m.st.muted.Render(" loading")
	}
	if n := m.liNote[a.name]; n != "" {
		head += "\n" + m.st.muted.Render(n)
	}
	rows := m.liRows[a.name]
	qd := m.queuedFor("linkedin", a.name)
	if len(rows)+len(qd) == 0 {
		return head + "\n\n" + m.st.muted.Render("Nothing yet. n to post.")
	}
	var table [][]string
	for _, j := range qd {
		table = append(table, []string{when(j.At), jobState(j), oneLine(jobText(j, "linkedin"), 200)})
	}
	for _, r := range rows {
		from := "postr"
		if r.fromPage {
			from = "page"
		}
		table = append(table, []string{when(r.at), from, oneLine(r.text, 200)})
	}
	return head + "\n\n" + m.rowsView([]string{"WHEN", "FROM", "TEXT"}, table, mw, mh-3, func(r, c int) color.Color {
		if r < len(qd) && c < 2 {
			return m.stateColor(jobState(qd[r]))
		}
		return nil
	})
}

func (m *app) keyLI(key string) tea.Cmd {
	a, ok := m.curAcct("linkedin")
	if !ok {
		return nil
	}
	rows := m.liRows[a.name]
	qd := m.queuedFor("linkedin", a.name)
	if m.moveSel(key, len(qd)+len(rows)) {
		return nil
	}
	i := m.sel[tabLI]
	if i < len(qd) {
		switch key {
		case "enter":
			m.jobDetail(qd[i])
		case "d", "x":
			return m.cancelJob(qd[i])
		case "n":
			return m.liForm(a.name)
		}
		return nil
	}
	i -= len(qd)
	switch key {
	case "n":
		return m.liForm(a.name)
	case "o":
		ctx := m.ctx
		return m.run("Pages "+a.name+" can post to", scrMain, func() error {
			return cmdLI(ctx, []string{"orgs", "-a", a.name})
		}, nil)
	case "enter":
		if i < len(rows) {
			m.liDetail(a, rows[i])
		}
	case "d", "x":
		if i < len(rows) {
			return m.liDelete(a, rows[i])
		}
	}
	return nil
}

func (m *app) liDetail(a acct, r liRow) {
	m.openDetail(itemDetail{
		title: oneLine(r.text, 80),
		facts: []string{
			m.st.dot("linkedin") + " " + a.who + m.st.muted.Render("   posted "+when(r.at)),
			m.st.muted.Render(r.url),
		},
		body:    r.text,
		actions: []string{"Delete post", "Back"},
		do: func(string) tea.Cmd {
			m.scr = scrMain
			return m.liDelete(a, r)
		},
	})
}

func (m *app) liDelete(a acct, r liRow) tea.Cmd {
	ctx := m.ctx
	return m.review(review{
		title: "Delete LinkedIn post", back: scrMain, body: r.text,
		facts: []string{m.fact("as", a.name), m.fact("post", r.id), m.st.bad.Render("Deleted for good, there's no undo.")},
		send: func() tea.Cmd {
			return m.run("Deleting the post", scrMain, func() error {
				c, err := liClient(linkedin.ProfileName(a.name))
				if err != nil {
					return err
				}
				if err := c.Delete(ctx, r.id); err != nil {
					return err
				}
				fmt.Println("deleted", r.id)
				return history.MarkDeleted("linkedin", r.id)
			}, func() tea.Cmd { return m.loadAcc(a, true) })
		},
		dry: func(ctx context.Context) []check { return []check{liLoginCheck(ctx, a.name)} },
	})
}

// --- new post from anywhere ---

func (m *app) newPostForm() tea.Cmd {
	var opts []huh.Option[string]
	for _, a := range m.home.accounts {
		opts = append(opts, huh.NewOption(fmt.Sprintf("%-10s %-14s %s", platformName(a.platform), a.name, a.who), a.platform+":"+a.name))
	}
	if len(opts) == 0 {
		m.flash = "add an account first (Accounts, a)"
		return nil
	}
	pick := ""
	return m.showForm("New post", scrMain, func() tea.Cmd {
		p, acc, _ := strings.Cut(pick, ":")
		switch p {
		case "instagram":
			return m.igForm(acc)
		case "linkedin":
			return m.liForm(acc)
		}
		c, err := m.ytClient(acc)
		if err != nil {
			return m.fail("Opening YouTube", err)
		}
		m.yt = c
		return m.uploadForm()
	}, huh.NewGroup(huh.NewSelect[string]().Title("Post where?").Options(opts...).Value(&pick).
		Validate(func(s string) error {
			if s == "" {
				return errors.New("pick one")
			}
			return nil
		})))
}
