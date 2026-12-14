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
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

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

type menuEntry struct{ section, label, platform string }

var menu = []menuEntry{
	{"", "Home", ""},
	{"POST", "Schedule this folder", ""},
	{"POST", "Post to Instagram", "instagram"},
	{"POST", "Post to LinkedIn", "linkedin"},
	{"POST", "Upload to YouTube", "youtube"},
	{"MANAGE", "YouTube videos", "youtube"},
	{"MANAGE", "Queue", ""},
	{"MANAGE", "Accounts", ""},
	{"", "Quit", ""},
}

var menuItems = func() []string {
	out := make([]string, len(menu))
	for i, e := range menu {
		out[i] = e.label
	}
	return out
}()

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

	// accounts, and the terminal handed to "postr auth"
	asel    int
	in, out *os.File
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
	m := &app{ctx: ctx, st: newStyles(dark), dir: cwd, in: in, out: out}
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
	case scrAccounts:
		return m.updateAccounts(msg)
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

	main := lipgloss.NewStyle().Width(mw).Height(mh).MaxHeight(mh).PaddingLeft(1).Render(m.body(mw))
	footer := m.st.muted.Render(" " + m.help())
	if m.flash != "" {
		footer = m.st.flash.Render(" "+m.flash) + "  " + footer
	}
	v := tea.NewView(lipgloss.JoinVertical(lipgloss.Left,
		m.header(), lipgloss.JoinHorizontal(lipgloss.Top, m.sidebar(mh), " ", main), footer))
	v.AltScreen = true
	v.WindowTitle = "postr"
	return v
}

func (m *app) body(mw int) string {
	switch m.scr {
	case scrForm:
		return m.st.section.Render(m.formName) + "\n\n" + m.form.View()
	case scrTask:
		return m.viewTask()
	case scrPreview:
		return m.viewPreview(mw)
	case scrVideos:
		return m.vlist.View()
	case scrVideo:
		return m.viewVideo(mw)
	case scrQueue:
		return m.viewQueue(mw)
	case scrAccounts:
		return m.viewAccounts(mw)
	}
	return m.viewHome(mw)
}

// header: name and folder on the left, logged-in accounts per platform on the right.
func (m *app) header() string {
	left := m.st.title.Render("postr") + m.st.muted.Render("  "+shortPath(m.dir))
	if m.yt != nil {
		left += "  " + m.st.dot("youtube") + m.st.muted.Render(" "+m.yt.Account)
	}
	count := map[string]int{}
	for _, a := range m.home.accounts {
		count[a.platform]++
	}
	var chips []string
	for _, p := range []string{"youtube", "instagram", "linkedin"} {
		c := lipgloss.NewStyle().Foreground(m.st.platformColor(p))
		chips = append(chips, c.Render("● "+platformName(p))+m.st.muted.Render(fmt.Sprintf(" %d", count[p])))
	}
	right := strings.Join(chips, "   ") + " "
	gap := m.w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *app) sidebar(mh int) string {
	var b strings.Builder
	inner := sidebarW - 4
	focus := m.scr == scrHome || m.scr == scrAccounts
	last := ""
	for i, e := range menu {
		if e.section != last {
			if e.section != "" {
				b.WriteString("\n" + m.st.muted.Bold(true).Render(e.section) + "\n")
			} else {
				b.WriteString("\n")
			}
			last = e.section
		}
		line := m.st.dot(e.platform) + " " + e.label
		switch {
		case i == m.menu && focus:
			b.WriteString(lipgloss.NewStyle().Background(m.st.accentC).Foreground(lipgloss.Color("#FFFFFF")).
				Bold(true).Width(inner).Render(" "+e.label) + "\n")
		case i == m.menu:
			b.WriteString(m.st.selected.Render("▌") + m.st.selected.Render(e.label) + "\n")
		default:
			b.WriteString(line + "\n")
		}
	}
	return m.st.panel.Width(sidebarW).Height(mh).Render(strings.TrimPrefix(b.String(), "\n"))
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
	case scrAccounts:
		return "up/down pick  a add account  enter log in again  esc back"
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
