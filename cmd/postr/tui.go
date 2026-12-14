package main

// The interactive app (postr with no arguments). Built on Charm's Bubble Tea,
// Bubbles, Lip Gloss and Huh. It calls the same functions as the subcommands;
// anything they print while a task runs is captured into the task's log panel.

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

type screen int

const (
	scrHome screen = iota
	scrForm
	scrTask
	scrPreview
	scrVideos
	scrVideo
	scrQueue
	scrAccounts
)

var menuItems = []string{
	"Home",
	"Schedule this folder",
	"Post to Instagram",
	"Post to LinkedIn",
	"YouTube videos",
	"Upload to YouTube",
	"Queue",
	"Accounts",
	"Quit",
}

// messages
type (
	logMsg      string
	taskDoneMsg struct{ err error }
	homeMsg     homeData
	videosMsg   struct {
		vids []youtube.Video
		err  error
	}
	jobsMsg struct {
		jobs []*queue.Job
		err  error
	}
	playlistsMsg struct {
		pls []youtube.Playlist
		err error
	}
)

type app struct {
	ctx  context.Context
	st   styles
	w, h int

	scr   screen
	menu  int
	flash string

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

	// schedule preview
	dir   string
	slots []slot

	// youtube
	yt       *youtube.Client
	vlist    list.Model
	vids     []youtube.Video
	video    youtube.Video
	vaction  int
	comments []youtube.Comment

	// queue
	jobs []*queue.Job
	qsel int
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
	m := &app{ctx: ctx, st: newStyles(dark), dir: cwd}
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
	return tea.Batch(loadHome(m.dir), m.spin.Tick)
}

func (m *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
		return m, nil

	case videosMsg:
		if msg.err != nil {
			return m, m.fail("Loading videos", msg.err)
		}
		m.vids = msg.vids
		m.setVideos()
		m.scr = scrVideos
		return m, nil

	case jobsMsg:
		if msg.err != nil {
			return m, m.fail("Loading the queue", msg.err)
		}
		m.jobs = msg.jobs
		m.qsel = min(m.qsel, max(0, len(m.jobs)-1))
		return m, nil

	case videoRefreshed:
		m.video = msg.v
		if msg.vids != nil {
			m.vids = msg.vids
			m.setVideos()
		}
		return m, nil

	case playlistsMsg:
		if msg.err != nil {
			return m, m.fail("Loading playlists", msg.err)
		}
		return m, m.playlistForm(msg.pls)

	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}

	switch m.scr {
	case scrForm:
		return m.updateForm(msg)
	case scrTask:
		return m.updateTask(msg)
	case scrPreview:
		return m.updatePreview(msg)
	case scrVideos:
		return m.updateVideos(msg)
	case scrVideo:
		return m.updateVideo(msg)
	case scrQueue:
		return m.updateQueue(msg)
	}
	return m.updateHome(msg)
}

// updateHome drives the sidebar. Home and Accounts are read-only screens.
func (m *app) updateHome(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "up", "k":
		m.menu = (m.menu - 1 + len(menuItems)) % len(menuItems)
	case "down", "j":
		m.menu = (m.menu + 1) % len(menuItems)
	case "q":
		return m, tea.Quit
	case "esc":
		m.scr, m.menu = scrHome, 0
	case "r":
		return m, loadHome(m.dir)
	case "enter", "right", "l":
		m.flash = ""
		return m, m.open(m.menu)
	}
	return m, nil
}

func (m *app) open(i int) tea.Cmd {
	switch menuItems[i] {
	case "Home":
		m.scr = scrHome
		return loadHome(m.dir)
	case "Schedule this folder":
		return m.scheduleForm()
	case "Post to Instagram":
		return m.igForm()
	case "Post to LinkedIn":
		return m.liForm()
	case "YouTube videos":
		return m.withYT(m.loadVideos)
	case "Upload to YouTube":
		return m.uploadForm()
	case "Queue":
		m.scr = scrQueue
		return loadJobs()
	case "Accounts":
		m.scr = scrAccounts
		return nil
	case "Quit":
		return tea.Quit
	}
	return nil
}

func (m *app) resize() {
	mw, mh := m.mainSize()
	m.logView.SetWidth(mw - 6)
	m.logView.SetHeight(max(3, mh-6))
	if m.vlist.Items() != nil {
		m.vlist.SetSize(mw-1, mh)
	}
	if m.form != nil {
		m.form = m.form.WithWidth(min(mw-2, 90))
	}
}

const sidebarW = 26

// mainSize is the content panel, right of the sidebar.
func (m *app) mainSize() (int, int) {
	return max(20, m.w-sidebarW-4), max(5, m.h-3)
}

func (m *app) View() tea.View {
	if m.w == 0 {
		return tea.NewView("")
	}
	mw, mh := m.mainSize()
	header := m.st.title.Render(" postr ") + m.st.muted.Render("  "+shortPath(m.dir))
	if m.yt != nil {
		header += m.st.muted.Render("   youtube: " + m.yt.Account)
	}

	var side strings.Builder
	for i, it := range menuItems {
		switch {
		case i == m.menu && (m.scr == scrHome || m.scr == scrAccounts):
			side.WriteString(m.st.selected.Render("> "+it) + "\n")
		case i == m.menu:
			side.WriteString(m.st.accent.Render("> "+it) + "\n")
		default:
			side.WriteString("  " + it + "\n")
		}
	}
	sidebar := m.st.panel.Width(sidebarW).Height(mh).Render(side.String())

	var body string
	switch m.scr {
	case scrForm:
		body = m.st.h1.Render(m.formName) + "\n\n" + m.form.View()
	case scrTask:
		body = m.viewTask()
	case scrPreview:
		body = m.viewPreview(mw)
	case scrVideos:
		body = m.vlist.View()
	case scrVideo:
		body = m.viewVideo(mw)
	case scrQueue:
		body = m.viewQueue(mw)
	case scrAccounts:
		body = m.viewAccounts(mw)
	default:
		body = m.viewHome(mw)
	}
	main := lipgloss.NewStyle().Width(mw).Height(mh).MaxHeight(mh).PaddingLeft(1).Render(body)

	footer := m.st.muted.Render(" " + m.help())
	if m.flash != "" {
		footer = m.st.flash.Render(" "+m.flash) + "  " + footer
	}
	v := tea.NewView(lipgloss.JoinVertical(lipgloss.Left,
		header, lipgloss.JoinHorizontal(lipgloss.Top, sidebar, " ", main), footer))
	v.AltScreen = true
	v.WindowTitle = "postr"
	return v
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
	case scrPreview:
		return "enter go ahead  esc cancel"
	case scrVideos:
		return "enter open  / filter  c switch channel  esc back"
	case scrVideo:
		return "up/down pick  enter run  esc back"
	case scrQueue:
		return "up/down pick  x cancel post  r retry  esc back"
	}
	return "up/down move  enter open  r refresh  q quit"
}

func shortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

// fail shows an error on the task screen so it can't scroll away unnoticed.
func (m *app) fail(what string, err error) tea.Cmd {
	m.scr, m.task, m.running, m.taskErr = scrTask, what, false, err
	m.taskBack, m.afterOK = scrHome, nil
	return nil
}

// --- home ---

type homeData struct {
	folder   string
	pending  []string
	accounts [][]string
	upcoming [][]string
}

func loadHome(dir string) tea.Cmd {
	return func() tea.Msg {
		var h homeData
		h.accounts = accountRows()
		if items, src, err := folder.Load(dir); err != nil {
			h.folder = "no videos here"
		} else {
			h.folder = fmt.Sprintf("%d videos, text from %s", len(items), src)
			for _, d := range allDests() {
				if slots, _, err := planFolder(dir, []dest{d}, ""); err == nil {
					h.pending = append(h.pending, fmt.Sprintf("%-14s %d to go", d.short(), len(slots)))
				}
			}
		}
		if store, err := queue.Open(); err == nil {
			jobs, _ := store.List()
			sort.Slice(jobs, func(a, b int) bool { return jobs[a].At.Before(jobs[b].At) })
			for _, j := range jobs {
				if j.Status == queue.Pending && len(h.upcoming) < 6 {
					h.upcoming = append(h.upcoming, []string{j.At.Local().Format("Mon Jan 02 15:04"),
						strings.Join(j.Spec.Targets, ","), jobLabel(j)})
				}
			}
		}
		return homeMsg(h)
	}
}

func allDests() []dest {
	var out []dest
	yts, _ := youtube.Accounts()
	for _, x := range yts {
		out = append(out, dest{"youtube", x.Name})
	}
	igs, _ := instagram.Accounts()
	for _, x := range igs {
		out = append(out, dest{"instagram", x.Name})
	}
	lis, _ := linkedin.Accounts()
	for _, x := range lis {
		out = append(out, dest{"linkedin", x.Name})
	}
	return out
}

func accountRows() [][]string {
	var rows [][]string
	yts, _ := youtube.Accounts()
	for _, x := range yts {
		rows = append(rows, []string{"YouTube", x.Name, or(x.Channel, "?"), "renews itself"})
	}
	igs, _ := instagram.Accounts()
	for _, x := range igs {
		rows = append(rows, []string{"Instagram", x.Name, x.Username, "until " + day(x.Expires)})
	}
	lis, _ := linkedin.Accounts()
	for _, x := range lis {
		login := "until " + day(x.Expires)
		if time.Until(x.Expires) < 7*24*time.Hour {
			login += " (renew)"
		}
		rows = append(rows, []string{"LinkedIn", x.Name, or(x.Label, x.Author), login})
	}
	return rows
}

func (m *app) viewHome(mw int) string {
	var b strings.Builder
	b.WriteString(m.st.h1.Render("This folder") + "  " + m.st.muted.Render(filepath.Base(m.dir)) + "\n")
	b.WriteString(m.home.folder + "\n")
	for _, p := range m.home.pending {
		b.WriteString(m.st.muted.Render("  "+p) + "\n")
	}
	b.WriteString("\n" + m.st.h1.Render("Up next") + "\n")
	if len(m.home.upcoming) == 0 {
		b.WriteString(m.st.muted.Render("nothing queued for Instagram or LinkedIn") + "\n")
	} else {
		b.WriteString(m.table([]string{"WHEN", "TO", "POST"}, m.home.upcoming, mw) + "\n")
		if ok, known := daemonRunning(); known && !ok {
			b.WriteString(m.st.warn.Render("The scheduler isn't running, so these won't go out. Run: postr daemon install") + "\n")
		}
	}
	b.WriteString("\n" + m.st.h1.Render("Accounts") + "\n")
	if len(m.home.accounts) == 0 {
		b.WriteString("Nothing logged in yet. In a terminal: postr auth youtube|instagram|linkedin --account NAME\n")
	} else {
		b.WriteString(m.table([]string{"", "ACCOUNT", "POSTS AS", "LOGIN"}, m.home.accounts, mw))
	}
	return b.String()
}

func (m *app) viewAccounts(mw int) string {
	rows := accountRows()
	var b strings.Builder
	b.WriteString(m.st.h1.Render("Accounts") + "\n\n")
	if len(rows) > 0 {
		b.WriteString(m.table([]string{"", "ACCOUNT", "POSTS AS", "LOGIN"}, rows, mw) + "\n\n")
	}
	b.WriteString(m.st.muted.Render("Add or refresh a login from a normal terminal (it prints a browser link):") + "\n")
	b.WriteString("  postr auth youtube --account NAME\n")
	b.WriteString("  postr auth instagram --account NAME\n")
	b.WriteString("  postr auth linkedin --account me\n")
	b.WriteString("  postr auth linkedin --org --account COMPANY\n")
	return b.String()
}
