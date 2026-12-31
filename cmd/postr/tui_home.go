package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/service"
	"github.com/nkapila6/postr/internal/status"
	"github.com/nkapila6/postr/internal/youtube"
)

// --- data ---

type acct struct {
	platform, name, who, login string
	page                       bool   // LinkedIn company page
	urn                        string // LinkedIn author
	state                      int    // 0 fine, 1 renew soon, 2 expired
}

type homeData struct {
	clips    int
	src      string
	pending  []dest
	left     []int
	accounts []acct
	upcoming []*queue.Job
	waiting  int
}

func loadHome(dir string) tea.Cmd {
	return func() tea.Msg {
		var h homeData
		h.accounts = accounts()
		if items, src, err := folder.Load(dir); err == nil {
			h.clips, h.src = len(items), src
			for _, d := range allDests() {
				if slots, _, err := planFolder(dir, []dest{d}, ""); err == nil {
					h.pending = append(h.pending, d)
					h.left = append(h.left, len(slots))
				}
			}
		}
		if store, err := queue.Open(); err == nil {
			jobs, _ := store.List()
			sort.Slice(jobs, func(a, b int) bool { return jobs[a].At.Before(jobs[b].At) })
			for _, j := range jobs {
				if j.Status == queue.Pending {
					h.waiting++
					if len(h.upcoming) < 6 {
						h.upcoming = append(h.upcoming, j)
					}
				}
			}
		}
		return homeMsg(h)
	}
}

func allDests() []dest {
	var out []dest
	for _, a := range accounts() {
		out = append(out, dest{a.platform, a.name})
	}
	return out
}

func accounts() []acct {
	var out []acct
	yts, _ := youtube.Accounts()
	for _, x := range yts {
		out = append(out, acct{platform: "youtube", name: x.Name, who: or(x.Channel, "?"), login: "renews itself"})
	}
	igs, _ := instagram.Accounts()
	for _, x := range igs {
		if x.Unified && x.Expires.IsZero() {
			out = append(out, acct{platform: "instagram", name: x.Name, who: x.Username, login: "set in Meta"})
			continue
		}
		out = append(out, expiry(acct{platform: "instagram", name: x.Name, who: x.Username}, x.Expires))
	}
	lis, _ := linkedin.Accounts()
	for _, x := range lis {
		who := or(x.Label, x.Author)
		if x.Page() {
			who += " (page)"
		}
		out = append(out, expiry(acct{platform: "linkedin", name: x.Name, who: who, page: x.Page(), urn: x.Author}, x.Expires))
	}
	return out
}

func expiry(a acct, t time.Time) acct {
	switch left := time.Until(t); {
	case t.IsZero():
		a.login = "unknown"
	case left <= 0:
		a.login, a.state = "expired "+day(t), 2
	case left < 7*24*time.Hour:
		a.login, a.state = "until "+day(t)+", renew", 1
	default:
		a.login = "until " + day(t)
	}
	return a
}

// --- home ---

func (m *app) card(title, big, small string, c color.Color, w int) string {
	in := max(4, w-6)
	return m.tile(m.st.muted.Render(oneLine(title, in)), lipgloss.NewStyle().Foreground(c).Bold(true).Render(oneLine(big, in)),
		strings.Split(small, "\n"), w)
}

// tile is a stat card w columns wide, border included. title and big come
// styled; lines are cut to fit instead of wrapping, so a row of tiles stays
// one height.
func (m *app) tile(title, big string, lines []string, w int) string {
	in := max(4, w-6)
	var b strings.Builder
	b.WriteString(title + "\n" + big)
	for _, l := range lines {
		b.WriteString("\n" + m.st.muted.Render(oneLine(l, in)))
	}
	return outerW(m.st.card, w).Render(b.String())
}

// outerW sets a bordered style's width so it renders w columns in all,
// whether or not this lipgloss counts the border in Width.
func outerW(st lipgloss.Style, w int) lipgloss.Style {
	extra := lipgloss.Width(st.Width(20).Render("")) - 20
	return st.Width(max(1, w-extra))
}

// spread splits mw columns into n widths with a one-column gap between.
func spread(mw, n int) []int {
	free := mw - (n - 1)
	out := make([]int, n)
	for i := range out {
		out[i] = free / n
		if i < free%n {
			out[i]++
		}
	}
	return out
}

// tileRows lays tiles out edge to edge, as many per row as fit at min wide.
func tileRows(mw, minW int, render []func(w int) string) string {
	per := max(1, mw/minW)
	// balance the rows: five tiles that fit four across go 3 and 2, not 4 and 1
	if n := len(render); n > per {
		lines := (n + per - 1) / per
		per = (n + lines - 1) / lines
	}
	var rows []string
	for i := 0; i < len(render); i += per {
		chunk := render[i:min(i+per, len(render))]
		var cells []string
		for k, w := range spread(mw, len(chunk)) {
			if k > 0 {
				cells = append(cells, " ")
			}
			cells = append(cells, chunk[k](w))
		}
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, cells...))
	}
	return strings.Join(rows, "\n")
}

// tlItem is one row of the Home timeline: something coming up or something that went out.
type tlItem struct {
	at                       time.Time
	platform, account, state string
	title, stats, url        string
	thumb                    string     // picture key for thumbFor
	score                    int        // views (YouTube) or likes (Instagram)
	job                      *queue.Job // set for queued posts, which can be dragged
	open                     func()
}

// timeline merges every account's posts and the queue, upcoming first.
func (m *app) timeline() []tlItem {
	var up, past []tlItem
	add := func(it tlItem) {
		if it.at.After(time.Now()) {
			up = append(up, it)
		} else {
			past = append(past, it)
		}
	}
	for acc, vids := range m.ytVids {
		for _, v := range vids {
			v, acc := v, acc
			it := tlItem{platform: "youtube", account: acc, title: v.Title, url: v.URL(), thumb: v.Thumbnail,
				stats: fmt.Sprintf("%d views", v.Views), state: v.Privacy, score: int(v.Views)}
			if v.Scheduled() {
				it.state = "scheduled"
				it.at, _ = time.Parse(time.RFC3339, v.PublishAt)
			} else {
				it.at, _ = time.Parse(time.RFC3339, v.Published)
			}
			it.open = func() {
				if c, err := m.ytClient(acc); err == nil {
					m.yt = c
					m.openVideo(v)
				}
			}
			add(it)
		}
	}
	for acc, media := range m.igMedia {
		a := m.findAcct("instagram", acc)
		for _, x := range media {
			x := x
			t, _ := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp)
			first, _, _ := strings.Cut(x.Caption, "\n")
			add(tlItem{at: t, platform: "instagram", account: acc, state: "posted", title: first, url: x.Permalink, thumb: x.Preview(),
				stats: fmt.Sprintf("%d likes", x.Likes), score: int(x.Likes), open: func() { m.igDetail(a, x) }})
		}
	}
	for acc, rows := range m.liRows {
		a := m.findAcct("linkedin", acc)
		for _, r := range rows {
			r := r
			add(tlItem{at: r.at, platform: "linkedin", account: acc, state: "posted", url: r.url,
				title: oneLine(r.text, 200), open: func() { m.liDetail(a, r) }})
		}
	}
	for _, j := range m.jobs {
		if j.Status == queue.Done {
			continue // shows up as the post itself
		}
		j := j
		state := "queued"
		if j.Status == queue.Failed {
			state = "failed"
			if j.Duplicate {
				state = "held"
			}
		} else if j.Attempts > 0 {
			state = "retrying"
		}
		who, _, _ := strings.Cut(status.JobLabel(j), ": ")
		_, text, _ := strings.Cut(status.JobLabel(j), ": ")
		it := tlItem{at: j.At, platform: strings.Join(j.Spec.Targets, ","), account: who, state: state,
			title: text, job: j, thumb: jobThumb(j), open: func() { m.jobDetail(j) }}
		if j.Status == queue.Failed {
			past = append(past, it) // failures stay visible at the top of the recent list
			continue
		}
		add(it)
	}
	sort.SliceStable(up, func(a, b int) bool { return up[a].at.Before(up[b].at) })
	sort.SliceStable(past, func(a, b int) bool {
		if stuck(past[a].state) != stuck(past[b].state) {
			return stuck(past[a].state)
		}
		return past[a].at.After(past[b].at)
	})
	return append(up, past...)
}

// stuck is a queued post that won't go out until someone looks at it.
func stuck(state string) bool { return state == "failed" || state == "held" }

func (m *app) findAcct(p, name string) acct {
	for _, a := range m.home.accounts {
		if a.platform == p && a.name == name {
			return a
		}
	}
	return acct{platform: p, name: name, who: name}
}

func (m *app) stateColor(s string) color.Color {
	switch s {
	case "scheduled", "queued", "waiting":
		return m.st.accentC
	case "failed":
		return m.st.badC
	case "held", "retrying", "unlisted", "private":
		return m.st.warnC
	}
	return m.st.okC
}

func (m *app) viewHome(mw, mh int) string {
	h := m.home
	var b strings.Builder
	b.WriteString(m.todayStrip(mw) + "\n")
	cards := 3
	if mw >= 110 {
		cards = 4
	}

	clips, src := "none", "no clips in this folder"
	if h.clips > 0 {
		left := 0
		for _, n := range h.left {
			left = max(left, n)
		}
		clips, src = fmt.Sprintf("%d clips", h.clips), fmt.Sprintf("%d still to post, s to schedule", left)
	}
	up, failed, held := 0, 0, 0
	for _, j := range m.jobs {
		switch {
		case j.Status == queue.Failed && j.Duplicate:
			held++
		case j.Status == queue.Failed:
			failed++
		case j.Status == queue.Pending:
			up++
		}
	}
	qsmall := "Instagram + LinkedIn"
	qc := m.st.accentC
	switch {
	case failed > 0:
		qsmall, qc = fmt.Sprintf("%d failed, see Queue (5)", failed), m.st.badC
	case held > 0:
		qsmall, qc = fmt.Sprintf("%d held, see Queue (5)", held), m.st.warnC
	}
	n := map[string]int{}
	for _, a := range h.accounts {
		n[a.platform]++
	}
	accLine := fmt.Sprintf("%d YT  %d IG  %d LinkedIn", n["youtube"], n["instagram"], n["linkedin"])
	top := []func(int) string{
		func(w int) string { return m.card("this folder: "+filepath.Base(m.dir), clips, src, m.st.accentC, w) },
		func(w int) string { return m.card("queue", fmt.Sprintf("%d waiting", up), qsmall, qc, w) },
		func(w int) string {
			return m.card("accounts", fmt.Sprintf("%d logged in", len(h.accounts)), accLine, m.st.accentC, w)
		},
	}
	if cards == 4 {
		top = append(top, func(w int) string { return m.sparkCard(w, true) })
	}
	b.WriteString(tileRows(mw, 1, top) + "\n")

	items := m.timeline()
	days := byDay(items)
	if m.homeLanes {
		return b.String() + m.lanesView(items, mw, mh-7)
	}
	if m.homeCal {
		return b.String() + m.monthGrid(days, mw, mh-7)
	}
	listH := mh - 8
	if m.homeView == 0 {
		// the stats page scrolls as a whole: j/k, page keys, the wheel
		lines := strings.Split(b.String()+m.fullDashboard(mw), "\n")
		room := mh - 1
		m.dashMax = max(0, len(lines)-room)
		m.dashTop = min(max(0, m.dashTop), m.dashMax)
		out := strings.Join(lines[m.dashTop:min(len(lines), m.dashTop+room)], "\n")
		hint := "v post list"
		if m.dashMax > 0 {
			hint = fmt.Sprintf("j/k or wheel to scroll (%d%%)   ", (m.dashTop*100)/m.dashMax) + hint
		}
		return out + "\n" + m.st.muted.Render(hint)
	}
	if mh >= 22 {
		wk := "Next 7 days"
		if m.weekOff != 0 {
			wk = midnight(time.Now()).AddDate(0, 0, 7*m.weekOff).Format("Week of Jan 02")
		}
		b.WriteString(m.st.section.Render(wk) + m.st.muted.Render("   < > another week   c month calendar") + "\n")
		b.WriteString(m.weekStrip(days, mw) + "\n")
		listH -= 8
	}
	loading := 0
	for _, v := range m.loading {
		if v {
			loading++
		}
	}
	head := m.st.section.Render("Everything, all accounts")
	if loading > 0 {
		head += "  " + m.spin.View() + m.st.muted.Render(fmt.Sprintf(" loading %d", loading))
	}
	var bad []string
	for k, err := range m.errs {
		if err != nil {
			bad = append(bad, k)
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		head += "  " + m.st.warn.Render("couldn't load "+strings.Join(bad, ", ")+", see Accounts (6)")
	}
	b.WriteString(head + "\n")
	if len(items) == 0 {
		if len(h.accounts) == 0 {
			b.WriteString(m.st.warn.Render("Nothing logged in yet. Open Accounts (6) and press a.") + "\n")
		} else if loading == 0 {
			b.WriteString(m.st.muted.Render("No posts yet.") + "\n")
		}
		return b.String()
	}
	rows := make([][]string, len(items))
	for i, it := range items {
		rows[i] = []string{when(it.at), "● " + it.account, it.state, oneLine(it.title, 200), it.stats}
	}
	b.WriteString(m.rowsView([]string{"WHEN", "ACCOUNT", "STATE", "POST", ""}, rows, mw, listH,
		func(r, c int) color.Color {
			switch c {
			case 1:
				return m.st.platformColor(strings.Split(items[r].platform, ",")[0])
			case 2:
				return m.stateColor(items[r].state)
			}
			return nil
		}))
	return b.String()
}

func (m *app) keyHome(key string) tea.Cmd {
	items := m.timeline()
	if key == "c" {
		m.homeCal, m.homeLanes = !m.homeCal, false
		return nil
	}
	if key == "H" {
		m.heatView()
		return nil
	}
	if key == "L" {
		m.homeLanes = !m.homeLanes
		return nil
	}
	if key == "B" {
		m.bestTimesView()
		return nil
	}
	if key == "v" {
		m.homeView = (m.homeView + 1) % 2
		return nil
	}
	if m.homeView == 0 && !m.homeCal && !m.homeLanes {
		_, mh := m.mainSize()
		switch key {
		case "down", "j":
			m.dashTop++
		case "up", "k":
			m.dashTop--
		case "pgdown", "space", "ctrl+d":
			m.dashTop += mh / 2
		case "pgup", "ctrl+u":
			m.dashTop -= mh / 2
		case "home":
			m.dashTop = 0
		case "end":
			m.dashTop = m.dashMax
		default:
			goto rest
		}
		m.dashTop = min(max(0, m.dashTop), m.dashMax)
		return nil
	}
rest:
	if m.homeLanes {
		return m.keyLanes(key, items)
	}
	if m.homeCal {
		if cmd, used := m.keyCalendar(key, byDay(items)); used {
			return cmd
		}
	}
	if m.moveSel(key, len(items)) {
		return nil
	}
	switch key {
	case "<", ",":
		m.weekOff--
		return nil
	case ">", ".":
		m.weekOff++
		return nil
	case "t":
		m.weekOff = 0
		return nil
	case "e":
		return m.editUpload()
	case "F":
		return m.gapsForm()
	case "C":
		return m.openInbox()
	case "s":
		return m.scheduleForm()
	case "n":
		return m.newPostForm()
	case "enter":
		if len(items) > 0 {
			items[m.sel[tabHome]].open()
		}
	}
	return nil
}

// progress draws a small bar of done/total.
func progressBar(done, total, width int, on, off color.Color) string {
	if total <= 0 {
		return strings.Repeat(" ", width)
	}
	n := done * width / total
	return lipgloss.NewStyle().Foreground(on).Render(strings.Repeat("━", n)) +
		lipgloss.NewStyle().Foreground(off).Render(strings.Repeat("━", width-n))
}

// --- accounts ---

func (m *app) acctColors(accs []acct) func(r, c int) color.Color {
	return func(r, c int) color.Color {
		switch c {
		case 0:
			return m.st.platformColor(accs[r].platform)
		case 3:
			return []color.Color{m.st.okC, m.st.warnC, m.st.badC}[accs[r].state]
		}
		return nil
	}
}

func (m *app) viewAccounts(mw int) string {
	accs := m.home.accounts
	var b strings.Builder
	b.WriteString(m.st.section.Render("Accounts") + "  " + m.st.muted.Render("a add   enter log in again") + "\n")
	if len(accs) == 0 {
		b.WriteString("Nothing logged in yet. Press " + m.st.accent.Render("a") + " to add an account.\n")
	} else {
		rows := make([][]string, len(accs))
		for i, a := range accs {
			login := a.login
			if _, ok := m.paused[a.platform+":"+a.name]; ok {
				login = "PAUSED  " + login
			}
			rows[i] = []string{"● " + platformName(a.platform), a.name, a.who, login}
		}
		m.sel[tabAccounts] = min(m.sel[tabAccounts], len(accs)-1)
		t := m.table([]string{"", "ACCOUNT", "POSTS AS", "LOGIN"}, rows, mw,
			tableOpts{sel: m.sel[tabAccounts], color: m.acctColors(accs)})
		m.anchor("rows", t)
		m.rowStart, m.rowN = 0, len(rows)
		b.WriteString(t + "\n")
		b.WriteString(m.st.muted.Render("YouTube logins renew themselves. Instagram renews while postr runs; LinkedIn needs a fresh login every 60 days.") + "\n")
	}

	b.WriteString("\n" + m.st.section.Render("Scheduler") + "  ")
	switch ok, known := m.scheduler(); {
	case ok:
		b.WriteString(m.st.ok.Render("on") + m.st.muted.Render("  posts queued Instagram and LinkedIn posts on time, starts at login") + "\n")
	case known:
		b.WriteString(m.st.warn.Render("off") + m.st.muted.Render("  queued posts won't go out until you turn it on (i)") + "\n")
	default:
		b.WriteString(m.st.muted.Render("needs macOS or Linux with systemd; elsewhere run `postr run` as a service") + "\n")
	}
	b.WriteString(m.st.muted.Render("i turn on   u turn off   g post what's due now   l show its log") + "\n")
	b.WriteString("\n" + m.st.muted.Render("postr "+version+", data in "+shortPath(configDir())) + "\n")
	return b.String()
}

func configDir() string {
	d, err := config.Dir()
	if err != nil {
		return "?"
	}
	return d
}

func (m *app) keyAccounts(key string) tea.Cmd {
	accs := m.home.accounts
	if m.moveSel(key, len(accs)) {
		return nil
	}
	ctx := m.ctx
	switch key {
	case "a", "+":
		return m.addAccountForm()
	case "enter":
		if len(accs) > 0 {
			a := accs[m.sel[tabAccounts]]
			return m.authCmd(a.platform, a.name, a.page)
		}
	case "i":
		return m.run("Turning the scheduler on", scrMain, func() error { return cmdDaemon([]string{"install"}) }, nil)
	case "u":
		yes := false
		return m.showForm("Turn the scheduler off", scrMain, func() tea.Cmd {
			if !yes {
				return nil
			}
			return m.run("Turning the scheduler off", scrMain, func() error { return cmdDaemon([]string{"uninstall"}) }, nil)
		}, huh.NewGroup(huh.NewConfirm().Title("Turn the scheduler off?").
			Description("Queued Instagram and LinkedIn posts won't go out until it's back on.").
			Affirmative("Turn off").Negative("Keep on").Value(&yes)))
	case "g":
		return m.runDue()
	case "p":
		if len(accs) > 0 {
			a := accs[m.sel[tabAccounts]]
			return m.togglePause(a.platform + ":" + a.name)
		}
	case "b":
		return m.backupForm()
	case "B":
		return m.restoreForm()
	case "l":
		return m.run("Scheduler log", scrMain, func() error {
			b, err := os.ReadFile(service.LogPath())
			if err != nil {
				return err
			}
			lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
			for _, l := range lines[max(0, len(lines)-200):] {
				fmt.Println(l)
			}
			return nil
		}, nil)
	}
	_ = ctx
	return nil
}

// runDue publishes whatever in the queue is due, like one tick of the scheduler.
// runDue posts every queued job whose time has come, after a review.
func (m *app) runDue() tea.Cmd {
	store, err := queue.Open()
	if err != nil {
		return m.fail("Opening the queue", err)
	}
	jobs, err := store.List()
	if err != nil {
		return m.fail("Reading the queue", err)
	}
	var due []*queue.Job
	now := time.Now()
	for _, j := range jobs {
		if j.Status == queue.Pending && !j.At.After(now) && !j.NextTry.After(now) {
			due = append(due, j)
		}
	}
	if len(due) == 0 {
		m.flash = "nothing is due yet"
		return nil
	}
	var facts []string
	for _, j := range due {
		facts = append(facts, m.fact(j.At.Format("Jan 02 15:04"), status.JobLabel(j)))
	}
	ctx := m.ctx
	return m.review(review{
		title: fmt.Sprintf("Post %d due job(s) now", len(due)), facts: facts, back: scrMain,
		send: func() tea.Cmd {
			return m.run("Posting what's due", scrMain, func() error {
				return cmdRun(ctx, []string{"--once"})
			}, func() tea.Cmd { return loadJobs })
		},
		dry: func(ctx context.Context) []check {
			var out []check
			for _, j := range due {
				s := j.Spec
				out = append(out, specChecks(ctx, &s, nil)...)
			}
			return out
		},
	})
}

func validAccountName(s string) error {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return errors.New("required")
	case strings.ContainsAny(s, " /\\"):
		return errors.New("a short id without spaces, like pgp or me")
	}
	return nil
}

func (m *app) addAccountForm() tea.Cmd {
	kind, name := "youtube", ""
	return m.showForm("Add an account", scrMain, func() tea.Cmd {
		switch kind {
		case "page":
			return m.authCmd("linkedin", strings.TrimSpace(name), true)
		default:
			return m.authCmd(kind, strings.TrimSpace(name), false)
		}
	},
		huh.NewGroup(huh.NewSelect[string]().Title("What are you adding?").Options(
			huh.NewOption("YouTube channel", "youtube"),
			huh.NewOption("Instagram account (professional)", "instagram"),
			huh.NewOption("LinkedIn, posting as you", "linkedin"),
			huh.NewOption("LinkedIn company page", "page"),
		).Value(&kind)),
		huh.NewGroup(huh.NewInput().Title("Short name for it").
			DescriptionFunc(func() string {
				switch kind {
				case "youtube":
					return "used with -a on the command line, e.g. pgp. The browser asks which channel."
				case "instagram":
					return "e.g. pgp. You'll paste an access token from the Meta app dashboard next."
				case "linkedin":
					return "usually me. You'll need the app's Client ID and secret (Auth tab)."
				}
				return "e.g. luxtron. Needs the Community Management app's Client ID and secret."
			}, &kind).
			PlaceholderFunc(func() string {
				if kind == "linkedin" {
					return "me"
				}
				return ""
			}, &kind).
			Value(&name).Validate(func(s string) error {
			if strings.TrimSpace(s) == "" && kind == "linkedin" {
				name = "me"
				return nil
			}
			return validAccountName(s)
		})),
	)
}

// authRun hands the terminal to "postr auth ..." so its prompts and browser
// link work as usual, then waits for Enter so the result stays readable.
type authRun struct {
	*exec.Cmd
	banner string
	errs   bytes.Buffer
}

func (a *authRun) SetStdin(r io.Reader) {
	if a.Stdin == nil {
		a.Stdin = r
	}
}

func (a *authRun) SetStdout(w io.Writer) {
	if a.Stdout == nil {
		a.Stdout = w
	}
}

func (a *authRun) SetStderr(w io.Writer) {
	if a.Stderr == nil {
		a.Stderr = io.MultiWriter(a.Stdout, &a.errs)
	}
}

func (a *authRun) Run() error {
	fmt.Fprint(a.Stdout, "\033[2J\033[H"+a.banner+"\n\n")
	err := a.Cmd.Run()
	if err != nil {
		fmt.Fprint(a.Stdout, "\n\033[31mlogin failed\033[0m")
	} else {
		fmt.Fprint(a.Stdout, "\n\033[32mlogged in\033[0m")
	}
	fmt.Fprint(a.Stdout, "  press enter to go back to postr ")
	bufio.NewReader(a.Stdin).ReadString('\n')
	return err
}

type authDoneMsg struct {
	what string
	err  error
	errs string
}

func (m *app) authCmd(platform, name string, page bool) tea.Cmd {
	exe, err := os.Executable()
	if err != nil {
		return m.fail("Login", err)
	}
	args := []string{"auth", platform, "--account", name}
	if page {
		args = append(args, "--org")
	}
	what := platformName(platform) + " " + name
	r := &authRun{Cmd: exec.Command(exe, args...),
		banner: "postr: logging in " + what + "   (ctrl+c to cancel)"}
	r.Stdin, r.Stdout = m.in, m.out
	r.Env = os.Environ()
	return tea.Exec(r, func(err error) tea.Msg {
		return authDoneMsg{what, err, strings.TrimSpace(r.errs.String())}
	})
}

func (m *app) authDone(msg authDoneMsg) tea.Cmd {
	m.scr, m.tab = scrMain, tabAccounts
	if msg.err != nil {
		err := msg.err
		if msg.errs != "" {
			err = errors.New(msg.errs)
		}
		m.fail("Logging in "+msg.what, err)
		m.taskBack = scrMain
		return loadHome(m.dir)
	}
	m.flash = "logged in: " + msg.what
	return loadHome(m.dir)
}
