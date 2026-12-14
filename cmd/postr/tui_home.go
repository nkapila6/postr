package main

import (
	"bufio"
	"bytes"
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

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

// --- data ---

type acct struct {
	platform, name, who, login string
	page                       bool // LinkedIn company page
	state                      int  // 0 fine, 1 renew soon, 2 expired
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
		out = append(out, expiry(acct{platform: "instagram", name: x.Name, who: x.Username}, x.Expires))
	}
	lis, _ := linkedin.Accounts()
	for _, x := range lis {
		who := or(x.Label, x.Author)
		if x.Page() {
			who += " (page)"
		}
		out = append(out, expiry(acct{platform: "linkedin", name: x.Name, who: who, page: x.Page()}, x.Expires))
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
	return m.st.card.Width(w).Render(
		m.st.muted.Render(title) + "\n" +
			lipgloss.NewStyle().Foreground(c).Bold(true).Render(big) + "\n" +
			m.st.muted.Render(small))
}

func (m *app) viewHome(mw int) string {
	h := m.home
	var b strings.Builder
	cw := max(18, (mw-6)/3)

	clips, src := "none", "no clips in this folder"
	if h.clips > 0 {
		clips, src = fmt.Sprintf("%d clips", h.clips), "text from "+h.src
	}
	sched, schedC := "not running", m.st.warnC
	if ok, known := daemonRunning(); ok {
		sched, schedC = "running", m.st.okC
	} else if !known {
		sched, schedC = "n/a", m.st.mutedC
	}
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top,
		m.card(filepath.Base(m.dir), clips, src, m.st.accentC, cw), " ",
		m.card("queue", fmt.Sprintf("%d waiting", h.waiting), "Instagram + LinkedIn", m.st.accentC, cw), " ",
		m.card("scheduler", sched, "posts the queue on time", schedC, cw)) + "\n\n")

	if len(h.pending) > 0 {
		b.WriteString(m.st.section.Render("Left to post from this folder") + "\n")
		for i, d := range h.pending {
			n := h.left[i]
			bar := progress(h.clips-n, h.clips, 20, m.st.platformColor(d.Platform), m.st.lineC)
			b.WriteString(fmt.Sprintf("  %s %-10s %-16s %s  %s\n", m.st.dot(d.Platform), platformName(d.Platform), d.Account,
				bar, m.st.muted.Render(fmt.Sprintf("%d of %d to go", n, h.clips))))
		}
		b.WriteString("\n")
	}

	b.WriteString(m.st.section.Render("Up next") + "\n")
	if len(h.upcoming) == 0 {
		b.WriteString(m.st.muted.Render("  nothing queued for Instagram or LinkedIn") + "\n")
	} else {
		var rows [][]string
		for _, j := range h.upcoming {
			rows = append(rows, []string{j.At.Local().Format("Mon Jan 02 15:04"), strings.Join(j.Spec.Targets, ","), jobLabel(j)})
		}
		b.WriteString(m.table([]string{"WHEN", "TO", "POST"}, rows, mw, tableOpts{sel: -1, color: func(r, c int) color.Color {
			if c == 1 {
				return m.st.platformColor(rows[r][1])
			}
			return nil
		}}) + "\n")
		if ok, known := daemonRunning(); known && !ok {
			b.WriteString(m.st.warn.Render("The scheduler isn't running, so these won't go out. Turn it on under Scheduler.") + "\n")
		}
	}

	if len(h.accounts) == 0 {
		b.WriteString("\n" + m.st.warn.Render("Nothing logged in yet. Open Accounts and press a.") + "\n")
	}
	return b.String()
}

// progress draws a small bar of done/total.
func progress(done, total, width int, on, off color.Color) string {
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
	b.WriteString(m.st.section.Render("Accounts") + "  " + m.st.muted.Render("a add   enter log in again") + "\n\n")
	if len(accs) == 0 {
		b.WriteString("Nothing logged in yet. Press " + m.st.accent.Render("a") + " to add an account.\n")
		return b.String()
	}
	rows := make([][]string, len(accs))
	for i, a := range accs {
		rows[i] = []string{"● " + platformName(a.platform), a.name, a.who, a.login}
	}
	m.asel = min(m.asel, len(accs)-1)
	b.WriteString(m.table([]string{"", "ACCOUNT", "POSTS AS", "LOGIN"}, rows, mw,
		tableOpts{sel: m.asel, color: m.acctColors(accs)}) + "\n\n")
	b.WriteString(m.st.muted.Render("YouTube logins renew themselves. Instagram renews while postr runs; LinkedIn needs a fresh login every 60 days.") + "\n")
	return b.String()
}

func (m *app) updateAccounts(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	n := len(m.home.accounts)
	switch k.String() {
	case "up", "k":
		if n > 0 {
			m.asel = (m.asel - 1 + n) % n
		}
	case "down", "j":
		if n > 0 {
			m.asel = (m.asel + 1) % n
		}
	case "a", "+":
		return m, m.addAccountForm()
	case "enter":
		if n > 0 {
			a := m.home.accounts[m.asel]
			return m, m.authCmd(a.platform, a.name, a.page)
		}
	case "r":
		return m, loadHome(m.dir)
	case "esc", "q", "left", "h":
		m.scr = scrHome
	}
	return m, nil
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
	return m.showForm("Add an account", scrAccounts, func() tea.Cmd {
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
	m.scr = scrAccounts
	if msg.err != nil {
		err := msg.err
		if msg.errs != "" {
			err = errors.New(msg.errs)
		}
		m.fail("Logging in "+msg.what, err)
		m.taskBack = scrAccounts
		return loadHome(m.dir)
	}
	m.flash = "logged in: " + msg.what
	return loadHome(m.dir)
}
