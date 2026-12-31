package main

// The interactive app (postr with no arguments). Built on Charm's Bubble Tea,
// Bubbles, Lip Gloss and Huh. It calls the same functions as the subcommands;
// anything they print while a task runs is captured into the task's log panel.
//
// Layout: tabs along the top (Home, YouTube, Instagram, LinkedIn, Queue,
// Accounts), a row of accounts under the platform tabs, the tab's content,
// and a key hint line. Forms, tasks and item details draw over the content.

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
	"github.com/nkapila6/postr/internal/youtube"
)

type screen int

const (
	scrMain screen = iota
	scrForm
	scrTask
	scrReview
	scrDetail
	scrDay
	scrInbox
)

const (
	tabHome = iota
	tabYT
	tabIG
	tabLI
	tabQueue
	tabAccounts
	tabSettings
	nTabs
)

var tabNames = [nTabs]string{"Home", "YouTube", "Instagram", "LinkedIn", "Queue", "Accounts", "Settings"}

// tabPlatform maps a platform tab to its platform name, "" for the others.
func tabPlatform(t int) string {
	switch t {
	case tabYT:
		return "youtube"
	case tabIG:
		return "instagram"
	case tabLI:
		return "linkedin"
	}
	return ""
}

// messages
type (
	logMsg      string
	taskDoneMsg struct{ err error }
	homeMsg     homeData
	jobsMsg     struct {
		jobs []*queue.Job
		err  error
	}
	playlistsMsg struct {
		pls []youtube.Playlist
		err error
	}
	ytLoaded struct {
		acc  string
		vids []youtube.Video
		err  error
	}
	igLoaded struct {
		acc         string
		media       []instagram.Media
		used, total int
		err         error
	}
	liLoaded struct {
		acc  string
		rows []liRow
		note string
	}
)

// detail is an item opened full-size: facts, text and a list of actions.
type itemDetail struct {
	thumb   string // picture URL, shown under the actions
	title   string
	facts   []string
	body    string
	raw     bool // body is already laid out (charts): don't wrap it
	actions []string
	do      func(action string) tea.Cmd
}

type app struct {
	// queue filters: an account key ("instagram:podcast") and a state from qStates
	qAcct, qState string

	ctx  context.Context
	st   styles
	w, h int

	scr   screen
	tab   int
	sel   [nTabs]int
	acc   map[string]int // platform -> index of the chosen account
	flash string
	// showKeys is the which-key panel at the bottom; off by default, ? toggles it
	showKeys bool
	// dry is the app's preview mode: on at start, D toggles. It only stops enter
	// on a review from posting; the scheduler posts the queue either way
	dry bool

	// Home: c flips between the list (with the week strip) and the month
	homeCal   bool
	homeLanes bool // L: lanes view, wins over homeCal
	homeView  int  // v toggles: 0 the stats page, 1 the post list
	dashTop   int  // scroll offset of the stats page
	dashMax   int
	lanes     laneState
	calDay    time.Time
	weekOff   int

	// mouse: where the last frame put things (tui_mouse.go)
	anchors    map[string]int
	anchorText map[string]string
	rowStart   int
	rowN       int
	keyHits    []keyHit
	weekW      int
	calStart   time.Time
	calCW      int
	calCH      int
	calWeeks   int
	menu       menuState
	pal        palette
	day        dayView
	inbox      inboxState
	detBack    screen // where esc on a detail goes
	undoLast   *queue.Undo
	marked     map[string]bool      // Queue posts picked for a bulk action
	paused     map[string]time.Time // accounts on hold
	schedAt    time.Time            // when the scheduler state was last checked
	postingAt  time.Time            // when publishing.json was last read
	posting    string               // what the scheduler is posting right now, or ""
	live       liveState            // state files last seen, for reloading (tui_live.go)
	schedOK    bool
	schedLabel string // the running scheduler's version and commit, from daemon.json
	// restartEvery is a changed every waiting to restart the scheduler, which
	// happens on leaving Settings or quitting
	restartEvery string
	schedNote    string // which account's best hours a folder schedule used
	schedKnown   bool
	hit          bool           // the last click landed on something
	selectOnly   bool           // a click selects but doesn't open (right click)
	pending      func() tea.Cmd // what a click opens, run on release unless it became a drag
	pressX       int
	pressY       int
	drag         *dragState
	weekPer      int
	rv           review

	imgs    imgMode
	thumbs  map[string]*thumb
	nextImg uint32

	home homeData

	// forms: one at a time, with what to do when it's submitted
	form     *huh.Form
	formName string
	onSubmit func() tea.Cmd
	formBack screen

	// tasks: a spinner, a log of what the work printed, then a result
	task     string
	running  bool
	taskErr  error
	logs     []string
	logView  viewport.Model
	spin     spinner.Model
	taskBack screen
	afterOK  func() tea.Cmd

	// opened item
	det  itemDetail
	dsel int

	// schedule preview
	dir   string
	slots []slot

	// per-account caches, keyed by account name
	ytC     map[string]*youtube.Client
	ytVids  map[string][]youtube.Video
	igMedia map[string][]instagram.Media
	igQuota map[string][2]int
	astats  feed.AccountStats
	// audience retention per video id, and the video waiting for a fetch
	retention map[string]retention
	retWant   *youtube.Video
	asked     bool // account stats requested once the post lists are in
	liRows    map[string][]liRow
	liNote    map[string]string
	errs      map[string]error // "platform:account"
	loading   map[string]bool

	// youtube tab
	yt       *youtube.Client // the channel being looked at
	vlist    list.Model
	vview    int // 0 all, 1 scheduled, 2 shorts
	video    youtube.Video
	comments []youtube.Comment
	plBrowse bool

	// queue
	jobs []*queue.Job

	// the terminal, handed to "postr auth"
	in, out *os.File
	tabX    [nTabs][2]int
	subX    [][2]int
}

func cmdTUI(ctx context.Context) error {
	if !isTTY() {
		fmt.Print(usage)
		return nil
	}
	in, out, err := tea.OpenTTY()
	if err != nil {
		fmt.Print(usage)
		return nil
	}
	defer in.Close()
	defer out.Close()
	dark := lipgloss.HasDarkBackground(in, out)

	// Everything the existing commands print goes to a pipe while the app runs;
	// the app draws on the tty directly, so the two never collide.
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	log.SetOutput(w)
	defer func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		log.SetOutput(oldErr)
		w.Close()
	}()

	cwd, _ := os.Getwd()
	m := &app{ctx: ctx, st: newStyles(dark), dir: cwd, in: in, out: out,
		acc: map[string]int{}, ytC: map[string]*youtube.Client{}, ytVids: map[string][]youtube.Video{},
		igMedia: map[string][]instagram.Media{}, igQuota: map[string][2]int{},
		liRows: map[string][]liRow{}, liNote: map[string]string{},
		errs: map[string]error{}, loading: map[string]bool{}, dry: settingValue("start") != "live", showKeys: settingValue("keys") == "shown", calDay: midnight(time.Now()),
		imgs: imageMode(), thumbs: map[string]*thumb{}}
	m.spin = spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(m.st.accent))
	m.logView = viewport.New()
	p := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(out), tea.WithContext(ctx))

	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			p.Send(logMsg(stripANSI(sc.Text())))
		}
	}()
	_, err = p.Run()
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func (m *app) Init() tea.Cmd {
	return tea.Batch(loadHome(m.dir), loadJobs, m.spin.Tick, liveTick())
}

// Update runs the real update, then fetches any pictures the new screen needs.
func (m *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if t, ok := msg.(thumbMsg); ok {
		return m, m.gotThumb(t)
	}
	if _, ok := msg.(dryMsg); ok && m.scr != scrReview {
		return m, nil
	}
	model, cmd := m.update(msg)
	if m.retWant != nil {
		cmd = tea.Batch(cmd, m.fetchRetention())
	}
	if !m.asked && len(m.ytVids)+len(m.igMedia) > 0 && !m.anyLoading() {
		m.asked = true
		cmd = tea.Batch(cmd, m.loadAcctStats(false))
	}
	return model, tea.Batch(cmd, m.wantThumbs())
}

func (m *app) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.resize()
		return m, nil

	case logMsg:
		mw, mh := m.mainSize()
		m.logs = append(m.logs, strings.Split(wrap(string(msg), max(20, mw-6)), "\n")...)
		if len(m.logs) > 2000 {
			m.logs = m.logs[len(m.logs)-2000:]
		}
		m.logView.SetHeight(min(len(m.logs), max(3, mh-6)))
		m.logView.SetContent(strings.Join(m.logs, "\n"))
		m.logView.GotoBottom()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case taskDoneMsg:
		m.running, m.taskErr = false, msg.err
		return m, nil

	case homeMsg:
		m.home = homeData(msg)
		// the account list may have changed; fetch anything not loaded yet
		return m, m.loadAll(false)

	case jobsMsg:
		var cmd tea.Cmd
		if msg.err == nil {
			if m.jobs != nil {
				cmd = m.settled(m.jobs, msg.jobs)
			}
			m.jobs = msg.jobs
		}
		m.paused, _ = queue.Paused()
		return m, cmd

	case liveMsg:
		return m, m.onLive()

	case retentionMsg:
		m.gotRetention(msg)
		return m, nil
	case acctStatsMsg:
		m.astats = feed.AccountStats(msg)
		return m, nil
	case inboxMsg:
		m.inbox.items, m.inbox.errs, m.inbox.loading = msg.items, msg.errs, false
		return m, nil
	case ytLoaded:
		m.loading["youtube:"+msg.acc] = false
		m.errs["youtube:"+msg.acc] = msg.err
		if msg.err == nil {
			m.ytVids[msg.acc] = msg.vids
			go feed.Record(feed.YouTubeRows(msg.acc, msg.vids))
		}
		if m.tab == tabYT && m.curAcc("youtube") == msg.acc {
			m.setVideos()
		}
		return m, nil

	case igLoaded:
		m.loading["instagram:"+msg.acc] = false
		m.errs["instagram:"+msg.acc] = msg.err
		if msg.err == nil {
			m.igMedia[msg.acc] = msg.media
			m.igQuota[msg.acc] = [2]int{msg.used, msg.total}
			go feed.Record(feed.InstagramRows(msg.acc, msg.media))
		}
		return m, nil

	case liLoaded:
		m.loading["linkedin:"+msg.acc] = false
		m.liRows[msg.acc], m.liNote[msg.acc] = msg.rows, msg.note
		return m, nil

	case videoRefreshed:
		m.video = msg.v
		if msg.vids != nil {
			m.ytVids[m.yt.Account] = msg.vids
			m.setVideos()
		}
		m.openVideo(msg.v)
		return m, nil

	case flashMsg:
		m.flash = string(msg)
		return m, nil

	case authDoneMsg:
		return m, m.authDone(msg)

	case playlistsMsg:
		if msg.err != nil {
			return m, m.fail("Loading playlists", msg.err)
		}
		return m, m.playlistForm(msg.pls)

	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.pal.on {
			return m, m.palKey(msg)
		}
		if m.menu.on {
			return m, m.menuKey(msg.String())
		}
		if s := msg.String(); (s == ":" || s == "ctrl+k") && (m.scr == scrMain || m.scr == scrDetail) &&
			!(m.tab == tabYT && m.vlist.FilterState() == list.Filtering) {
			return m, m.openPalette()
		}

	case tea.MouseClickMsg:
		if m.pal.on {
			return m, m.palClick(msg.Mouse())
		}
		if m.menu.on {
			return m, m.menuClick(msg.Mouse())
		}
		if msg.Mouse().Button == tea.MouseRight {
			return m, m.contextMenu(msg.Mouse())
		}
		return m, m.click(msg.Mouse())
	case tea.MouseWheelMsg:
		return m, m.wheel(msg.Mouse())
	case tea.MouseMotionMsg:
		m.dragMove(msg.Mouse())
		return m, nil
	case tea.MouseReleaseMsg:
		return m, m.release(msg.Mouse())
	}

	switch m.scr {
	case scrForm:
		return m.updateForm(msg)
	case scrTask:
		return m.updateTask(msg)
	case scrReview:
		return m.updateReview(msg)
	case scrDetail:
		return m.updateDetail(msg)
	case scrDay:
		return m.updateDay(msg)
	case scrInbox:
		return m.updateInbox(msg)
	}
	return m.updateMain(msg)
}

// --- tabs and accounts ---

// platformAccounts lists account names for a platform, in the order shown.
func (m *app) platformAccounts(p string) []acct {
	var out []acct
	for _, a := range m.home.accounts {
		if a.platform == p {
			out = append(out, a)
		}
	}
	return out
}

// curAcc is the chosen account on a platform tab, "" when there are none.
func (m *app) curAcc(p string) string {
	accs := m.platformAccounts(p)
	if len(accs) == 0 {
		return ""
	}
	i := min(m.acc[p], len(accs)-1)
	return accs[i].name
}

func (m *app) curAcct(p string) (acct, bool) {
	accs := m.platformAccounts(p)
	if len(accs) == 0 {
		return acct{}, false
	}
	return accs[min(m.acc[p], len(accs)-1)], true
}

func (m *app) setTab(t int) tea.Cmd {
	from := m.tab
	m.tab, m.flash = (t+nTabs)%nTabs, ""
	if from == tabSettings && m.tab != tabSettings && m.restartEvery != "" {
		return tea.Batch(m.restartForEvery(nil), m.loadTab(false))
	}
	m.resize() // the key panel height depends on the tab
	switch m.tab {
	case tabYT:
		m.setVideos()
	case tabQueue:
		return loadJobs
	}
	return m.loadTab(false)
}

func (m *app) switchAcc(delta int) tea.Cmd {
	p := tabPlatform(m.tab)
	n := len(m.platformAccounts(p))
	if p == "" || n == 0 {
		return nil
	}
	m.acc[p] = (m.acc[p] + delta + n) % n
	m.sel[m.tab] = 0
	if p == "youtube" {
		m.setVideos()
	}
	return m.loadTab(false)
}

// updateMain handles keys on a tab. Number keys, tab and [ ] work everywhere,
// except while typing a filter in the YouTube list.
func (m *app) updateMain(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if m.tab == tabYT && (!ok || m.vlist.FilterState() == list.Filtering) {
		return m.updateYT(msg)
	}
	if !ok {
		return m, nil
	}
	switch s := k.String(); s {
	case "1", "2", "3", "4", "5", "6", "7":
		return m, m.setTab(int(s[0] - '1'))
	case "tab":
		return m, m.setTab(m.tab + 1)
	case "shift+tab":
		return m, m.setTab(m.tab - 1)
	case "]":
		return m, m.switchAcc(1)
	case "[":
		return m, m.switchAcc(-1)
	case "w":
		m.openSelected()
		return m, nil
	case "ctrl+z":
		return m, m.undo()
	case "S":
		return m, m.scheduleForm()
	case "D":
		m.dry = !m.dry
		if m.dry {
			m.flash = "app sends: preview. Enter on a review only checks; the scheduler still posts the queue"
		} else {
			m.flash = "app sends: live. Enter on a review posts for real"
		}
		return m, nil
	case "?":
		m.showKeys = !m.showKeys
		m.resize()
		return m, nil
	case "q":
		if m.restartEvery != "" {
			return m, m.restartForEvery(func() tea.Cmd { return tea.Quit })
		}
		return m, tea.Quit
	case "r":
		m.flash = "refreshing"
		return m, tea.Batch(loadHome(m.dir), loadJobs, m.loadTab(true), m.loadAcctStats(true))
	}
	switch m.tab {
	case tabYT:
		return m.updateYT(msg)
	case tabIG:
		return m, m.keyIG(k.String())
	case tabLI:
		return m, m.keyLI(k.String())
	case tabQueue:
		return m, m.keyQueue(k.String())
	case tabAccounts:
		return m, m.keyAccounts(k.String())
	case tabSettings:
		return m, m.keySettings(k.String())
	}
	return m, m.keyHome(k.String())
}

// moveSel handles up/down on a row list of n items.
func (m *app) moveSel(key string, n int) bool {
	if n == 0 {
		return false
	}
	switch key {
	case "up", "k":
		m.sel[m.tab] = (m.sel[m.tab] - 1 + n) % n
	case "down", "j":
		m.sel[m.tab] = (m.sel[m.tab] + 1) % n
	case "home", "g":
		m.sel[m.tab] = 0
	case "end", "G":
		m.sel[m.tab] = n - 1
	default:
		return false
	}
	return true
}

// --- detail ---

func (m *app) openDetail(d itemDetail) {
	m.det, m.dsel, m.scr, m.detBack = d, 0, scrDetail, scrMain
}

func (m *app) updateDetail(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	n := len(m.det.actions)
	switch k.String() {
	case "up", "k":
		m.dsel = (m.dsel - 1 + n) % n
	case "down", "j":
		m.dsel = (m.dsel + 1) % n
	case "w":
		m.openSelected()
	case "esc", "q", "left", "h":
		m.scr = m.detBack
	case "enter":
		a := m.det.actions[m.dsel]
		if a == "Back" {
			m.scr = m.detBack
			return m, nil
		}
		return m, m.det.do(a)
	}
	return m, nil
}

func (m *app) viewDetail(mw, mh int) string {
	d := m.det
	var b strings.Builder
	b.WriteString(m.st.section.Render(d.title) + "\n")
	for _, f := range d.facts {
		b.WriteString(f + "\n")
	}
	b.WriteString("\n")
	var acts strings.Builder
	for i, a := range d.actions {
		if i == m.dsel {
			acts.WriteString(lipgloss.NewStyle().Background(m.st.accentC).Foreground(m.st.onAccentC).
				Bold(true).Width(30).Render(" "+a) + "\n")
		} else {
			acts.WriteString(" " + a + "\n")
		}
	}
	left := m.st.box.Width(34).Render(strings.TrimRight(acts.String(), "\n"))
	m.anchor("actions", left)
	if pic := m.thumbFor(d.thumb); pic != "" {
		left = lipgloss.JoinVertical(lipgloss.Left, left, " "+strings.ReplaceAll(pic, "\n", "\n "))
	}
	body := d.body
	if body == "" {
		body = m.st.muted.Render("(no text)")
	}
	bh := max(len(d.actions), mh-len(d.facts)-4)
	if !d.raw {
		body = wrap(body, max(16, mw-42))
	}
	right := m.st.box.Width(max(20, mw-36)).MaxHeight(bh + 2).Render(body)
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right))
	return b.String()
}

// --- layout ---

func (m *app) resize() {
	mw, mh := m.mainSize()
	m.logView.SetWidth(mw - 6)
	m.logView.SetHeight(max(3, mh-6))
	if m.vlist.Items() != nil {
		m.vlist.SetSize(mw-m.previewW(mw), mh-2)
	}
	if m.form != nil {
		m.form = m.form.WithWidth(min(mw-2, 90))
	}
}

// mainSize is the content area under the tab and account rows.
func (m *app) mainSize() (int, int) {
	return max(20, m.w-2), max(5, m.h-5-m.whichKeyHeight(m.w))
}

func (m *app) View() tea.View {
	if m.w == 0 {
		return tea.NewView("")
	}
	m.resetAnchors()
	m.keyHits = nil
	mw, mh := m.mainSize()
	main := lipgloss.NewStyle().Width(mw + 1).Height(mh).MaxHeight(mh).PaddingLeft(1).Render(m.body(mw, mh))
	footer := m.st.muted.Render(" " + m.help())
	if m.flash != "" {
		footer = m.st.flash.Render(" "+m.flash) + "  " + footer
	}
	parts := []string{m.header(), m.tabBar(), m.subBar(), main}
	if m.whichKeyHeight(m.w) > 0 {
		parts = append(parts, m.whichKey(m.w, lipgloss.Height(lipgloss.JoinVertical(lipgloss.Left, parts...))))
	}
	screen := lipgloss.JoinVertical(lipgloss.Left, append(parts, footer)...)
	m.placeAnchors(screen)
	screen = m.withPalette(m.withMenu(screen))
	v := tea.NewView(screen)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "postr"
	return v
}

func (m *app) body(mw, mh int) string {
	switch m.scr {
	case scrForm:
		return m.st.section.Render(m.formName) + "\n\n" + m.form.View()
	case scrTask:
		return m.viewTask()
	case scrReview:
		return m.viewReview(mw)
	case scrDetail:
		return m.viewDetail(mw, mh)
	case scrDay:
		return m.viewDay(mw, mh)
	case scrInbox:
		return m.viewInbox(mw, mh)
	}
	switch m.tab {
	case tabYT:
		return m.viewYT(mw, mh)
	case tabIG:
		return m.viewIG(mw, mh)
	case tabLI:
		return m.viewLI(mw, mh)
	case tabQueue:
		return m.viewQueue(mw, mh)
	case tabAccounts:
		return m.viewAccounts(mw)
	case tabSettings:
		return m.viewSettings(mw, mh)
	}
	return m.viewHome(mw, mh)
}

// header: name and folder on the left, scheduler state on the right.
func (m *app) header() string {
	left := m.st.title.Render("postr") + m.st.muted.Render("  "+shortPath(m.dir))
	mode := lipgloss.NewStyle().Background(m.st.warnC).Foreground(lipgloss.Color("#000000")).Bold(true).Render(" app sends: preview ")
	if !m.dry {
		mode = lipgloss.NewStyle().Background(m.st.badC).Foreground(m.st.onAccentC).Bold(true).Render(" app sends: live ")
	}
	left += "  " + mode
	next := m.nextPost()
	ok, known := m.scheduler()
	waiting := m.waiting()
	var sched string
	switch {
	case known && !ok && waiting > 0:
		sched = lipgloss.NewStyle().Background(m.st.badC).Foreground(m.st.onAccentC).Bold(true).
			Render(fmt.Sprintf(" scheduler off, %d waiting ", waiting))
	case ok:
		sched = m.st.muted.Render("scheduler ") + m.st.ok.Render("running")
	case known:
		sched = m.st.muted.Render("scheduler ") + m.st.warn.Render("off")
	default:
		sched = m.st.muted.Render("scheduler n/a")
	}
	var mismatch string
	if m.schedLabel != "" && !status.SameBuild(m.schedLabel, fullVersion()) {
		mismatch = m.st.warn.Render("   scheduler runs " + m.schedLabel)
	}
	ver := m.st.muted.Render("   " + fullVersion() + " ")
	// on a narrow screen the least useful parts go first
	for _, right := range []string{next + sched + mismatch + ver, sched + mismatch + ver, sched + mismatch, sched} {
		if gap := m.w - lipgloss.Width(left) - lipgloss.Width(right); gap >= 2 {
			return left + strings.Repeat(" ", gap) + right
		}
	}
	return left
}

func (m *app) tabBar() string {
	var b strings.Builder
	x := 0
	for t, name := range tabNames {
		label := fmt.Sprintf(" %d %s ", t+1, name)
		c := m.st.platformColor(tabPlatform(t))
		if c == nil {
			c = m.st.accentC
		}
		var s string
		if t == m.tab {
			s = lipgloss.NewStyle().Background(c).Foreground(m.st.onAccentC).Bold(true).Render(label)
		} else if tabPlatform(t) != "" {
			s = lipgloss.NewStyle().Foreground(c).Render(label)
		} else {
			s = m.st.muted.Render(label)
		}
		w := lipgloss.Width(s)
		m.tabX[t] = [2]int{x, x + w}
		b.WriteString(s + " ")
		x += w + 1
	}
	return b.String()
}

// subBar lists the platform's accounts; the chosen one is underlined in the platform colour.
func (m *app) subBar() string {
	m.subX = nil
	p := tabPlatform(m.tab)
	if p == "" || m.scr != scrMain {
		return m.st.border.Render(strings.Repeat("─", max(0, m.w)))
	}
	accs := m.platformAccounts(p)
	if len(accs) == 0 {
		return m.st.muted.Render(" no " + platformName(p) + " accounts yet, add one in Accounts (6)")
	}
	c := m.st.platformColor(p)
	var b strings.Builder
	b.WriteString(" ")
	x := 1
	cur := min(m.acc[p], len(accs)-1)
	for i, a := range accs {
		label := " " + a.name + " "
		var s string
		if i == cur {
			s = lipgloss.NewStyle().Foreground(c).Bold(true).Underline(true).Render(label)
		} else {
			s = m.st.muted.Render(label)
		}
		w := lipgloss.Width(s)
		m.subX = append(m.subX, [2]int{x, x + w})
		b.WriteString(s + " ")
		x += w + 1
	}
	if len(accs) > 1 {
		b.WriteString(m.st.muted.Render("  press [ or ] (or click a name) to switch"))
	}
	return b.String()
}

func (m *app) help() string {
	switch m.scr {
	case scrForm:
		return "tab/enter next  shift+tab back  esc cancel"
	case scrTask:
		if m.running {
			return "working...  ctrl+c quits (and stops what's running)"
		}
		return "enter/esc continue  up/down scroll"
	case scrReview:
		return m.reviewHelp()
	case scrDetail:
		return "up/down pick  enter run  w open in browser  esc back"
	case scrDay:
		return "arrows pick  enter open  < > another day  w open in browser  esc back"
	case scrInbox:
		return "up/down pick  enter reply  w open in browser  r reload  esc back"
	}
	if m.showKeys {
		return "" // the panel above says it all
	}
	// the panel is hidden by default: a few keys here, ? for the rest
	parts := []string{"? all keys"}
	for _, k := range m.tabKeys()[:min(4, len(m.tabKeys()))] {
		parts = append(parts, k.key+" "+k.desc)
	}
	return strings.Join(parts, "   ") + "   : search   q quit"
}

func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func platformName(p string) string {
	switch p {
	case "youtube":
		return "YouTube"
	case "instagram":
		return "Instagram"
	case "linkedin":
		return "LinkedIn"
	}
	return p
}

// fail shows an error on the task screen so it can't scroll away unnoticed.
func (m *app) fail(what string, err error) tea.Cmd {
	m.scr, m.task, m.running, m.taskErr = scrTask, what, false, err
	m.taskBack, m.afterOK = scrMain, nil
	return nil
}
