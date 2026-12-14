package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

// --- auth ---

func authInstagram(ctx context.Context, account, token string) error {
	if account == "" {
		return errors.New("name the account, e.g. postr auth instagram --account pgp --token -")
	}
	switch {
	case token == "-":
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		token = strings.TrimSpace(line)
	case token == "" && isTTY():
		// read without echo so the token never lands on screen or in shell history
		fmt.Fprint(os.Stderr, "Get a token at developers.facebook.com > My Apps > your app > Instagram (left sidebar) >\n"+
			"API setup with Unified login > Generate token next to the account. Paste it here (hidden): ")
		stty("-echo")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		stty("echo")
		fmt.Fprintln(os.Stderr)
		token = strings.TrimSpace(line)
	}
	if token == "" {
		return errors.New("no token given")
	}
	pickIG := func(accs []instagram.Me) (instagram.Me, error) {
		names := make([]string, len(accs))
		for i, a := range accs {
			names[i] = "@" + a.Username
		}
		if !isTTY() {
			return instagram.Me{}, fmt.Errorf("this token covers several accounts (%s); run it in a terminal to pick", strings.Join(names, ", "))
		}
		i := pick("Which Instagram account is "+account+"?", names)
		if i < 0 {
			return instagram.Me{}, errors.New("no account picked")
		}
		return accs[i], nil
	}
	t, err := instagram.Login(ctx, account, token, os.Getenv("POSTR_INSTAGRAM_APP_SECRET"), pickIG)
	if err != nil {
		return err
	}
	if t.Provider == "instagram-unified" {
		fmt.Printf("%s -> %s (Unified Login token; it lasts as long as the app's configuration says)\n", account, t.Label)
		return nil
	}
	fmt.Printf("%s -> %s, token good until %s (postr renews it as it goes)\n", account, t.Label, t.Expiry.Format("Mon Jan 02 2006"))
	return nil
}

// --- accounts ---

func printAllAccounts() error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PLATFORM\tACCOUNT\tPOSTS AS\tLOGIN GOOD UNTIL")
	yts, _ := youtube.Accounts()
	for _, a := range yts {
		fmt.Fprintf(w, "youtube\t%s\t%s\t%s\n", a.Name, or(a.Channel, "?"), "renews itself")
	}
	igs, _ := instagram.Accounts()
	for _, a := range igs {
		if a.Unified {
			fmt.Fprintf(w, "instagram\t%s\t%s\tset in Meta (Unified Login)\n", a.Name, a.Username)
		} else {
			fmt.Fprintf(w, "instagram\t%s\t%s\t%s (renews while postr runs)\n", a.Name, a.Username, day(a.Expires))
		}
	}
	lis, _ := linkedin.Accounts()
	for _, a := range lis {
		kind := "profile"
		if a.Page() {
			kind = "page"
		}
		fmt.Fprintf(w, "linkedin\t%s\t%s (%s)\t%s%s\n", a.Name, or(a.Label, a.Author), kind, day(a.Expires), soon(a.Expires))
	}
	if len(yts)+len(igs)+len(lis) == 0 {
		fmt.Println("nothing logged in yet: postr auth youtube|instagram|linkedin --account NAME")
		return nil
	}
	return w.Flush()
}

func day(t time.Time) string {
	if t.IsZero() {
		return "?"
	}
	return t.Format("Jan 02 2006")
}

func soon(t time.Time) string {
	if d := time.Until(t); !t.IsZero() && d < 7*24*time.Hour {
		return "  <- log in again soon"
	}
	return ""
}

// --- shared posting path ---

// submit publishes a spec now, or queues it for the scheduler if it's in the future.
func submit(ctx context.Context, s *post.Spec) error {
	if err := s.Validate(); err != nil {
		return err
	}
	store, err := queue.Open()
	if err != nil {
		return err
	}
	j := queue.NewJob(s)
	if s.At != nil && time.Until(*s.At) > time.Minute {
		if err := store.Add(j); err != nil {
			return err
		}
		fmt.Printf("queued %s for %s\n", j.ID, s.At.Local().Format("Mon Jan 02 15:04"))
		warnNoDaemon()
		return nil
	}
	eng := newEngine(false)
	perr := eng.Publish(ctx, j, nil)
	eng.Settle(j, perr)
	if err := store.Add(j); err != nil {
		return err
	}
	printResults(j)
	return perr
}

// daemonRunning reports whether the launchd agent is loaded. Off macOS we can't tell.
func daemonRunning() (bool, bool) {
	if runtime.GOOS != "darwin" {
		return false, false
	}
	err := exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), agentLabel)).Run()
	return err == nil, true
}

func warnNoDaemon() {
	if ok, known := daemonRunning(); known && !ok {
		fmt.Fprintln(os.Stderr, "note: the scheduler isn't running, so queued posts won't go out. Start it with: postr daemon install")
	}
}

func parseAt(s string) (*time.Time, error) {
	if s == "" || s == "now" {
		return nil, nil
	}
	t, err := folder.ParseWhen(s, time.Now())
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// textArg returns --text, or the contents of --text-file ("-" for stdin).
func textArg(text, file string) (string, error) {
	if file == "" {
		return unescape(text), nil
	}
	var b []byte
	var err error
	if file == "-" {
		var sb strings.Builder
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			sb.WriteString(sc.Text() + "\n")
		}
		return strings.TrimSpace(sb.String()), sc.Err()
	}
	if b, err = os.ReadFile(file); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// --- ig ---

func cmdIG(ctx context.Context, args []string) error {
	account, args := splitAccount(args)
	if len(args) == 0 {
		return errors.New("usage: postr ig accounts|post|list|quota, see postr help")
	}
	sub, args := args[0], args[1:]
	if sub == "accounts" {
		return printAllAccounts()
	}
	name, err := chooseIG(account)
	if err != nil {
		return err
	}

	switch sub {
	case "post":
		fs := flag.NewFlagSet("ig post", flag.ExitOnError)
		caption := fs.String("caption", "", `caption (\n for new lines)`)
		capFile := fs.String("caption-file", "", "read the caption from a file, - for stdin")
		at := fs.String("at", "", `when, e.g. "tomorrow 18:00" (default now)`)
		collab := fs.String("collab", "", "up to 3 collaborator usernames, comma separated")
		firstComment := fs.String("first-comment", "", "a comment posted right after, e.g. links or hashtags")
		hide := fs.Bool("reels-only", false, "keep a reel out of the main feed")
		cover := fs.String("cover", "", "cover image for a reel")
		thumb := fs.Int("thumb-ms", 0, "reel cover frame, in ms from the start")
		alt := fs.String("alt", "", "alt text for an image")
		dry := fs.Bool("dry-run", false, "show what would be posted")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr ig post FILE [FILE...] [--caption C] [--at WHEN]"); err != nil {
			return err
		}
		text, err := textArg(*caption, *capFile)
		if err != nil {
			return err
		}
		g := &post.InstagramOpts{Caption: text, Account: name, Collaborators: usernames(*collab), FirstComment: *firstComment,
			HideFromFeed: *hide, Cover: *cover, ThumbOffset: *thumb, AltText: *alt}
		if len(pos) > 1 {
			g.Carousel = pos
		} else {
			g.Media = pos[0]
		}
		s := &post.Spec{Targets: []string{"instagram"}, Instagram: g}
		if s.At, err = parseAt(*at); err != nil {
			return err
		}
		if *dry {
			if err := s.Validate(); err != nil {
				return err
			}
			return dryRun(s)
		}
		return submit(ctx, s)

	case "list", "ls":
		fs := flag.NewFlagSet("ig list", flag.ExitOnError)
		n := fs.Int("n", 20, "how many")
		parse(fs, args)
		c, err := instagram.Open(name)
		if err != nil {
			return err
		}
		ms, err := c.List(ctx, *n)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "WHEN\tTYPE\tLIKES\tCOMMENTS\tCAPTION\tLINK")
		for _, m := range ms {
			first, _, _ := strings.Cut(m.Caption, "\n")
			fmt.Fprintf(w, "%.10s\t%s\t%d\t%d\t%.50s\t%s\n", m.Timestamp, strings.ToLower(or(m.Product, m.Type)), m.Likes, m.Comments, first, m.Permalink)
		}
		return w.Flush()

	case "quota":
		c, err := instagram.Open(name)
		if err != nil {
			return err
		}
		used, total, err := c.Quota(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d of %d posts used in the last 24h\n", name, used, total)
		return nil

	case "whoami":
		c, err := instagram.Open(name)
		if err != nil {
			return err
		}
		me, err := c.Me(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%s  @%s  %s  token good until %s\n", name, me.Username, strings.ToLower(me.AccountType), day(c.Expiry()))
		return nil
	}
	return fmt.Errorf("unknown ig command %q (postr help)", sub)
}

func usernames(s string) []string {
	var out []string
	for _, u := range splitTags(s) {
		out = append(out, strings.TrimPrefix(u, "@"))
	}
	return out
}

func chooseIG(account string) (string, error) {
	name, err := instagram.Resolve(account)
	if err == nil || !isTTY() {
		return name, err
	}
	accs, _ := instagram.Accounts()
	if len(accs) < 2 {
		return "", err
	}
	labels := make([]string, len(accs))
	for i, a := range accs {
		labels[i] = fmt.Sprintf("%-10s %s", a.Name, a.Username)
	}
	i := pick("Which Instagram account?", labels)
	if i < 0 {
		return "", errors.New("no account picked")
	}
	return accs[i].Name, nil
}

// --- li ---

func cmdLI(ctx context.Context, args []string) error {
	account, args := splitAccount(args)
	if len(args) == 0 {
		return errors.New("usage: postr li accounts|post|delete|orgs, see postr help")
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "accounts":
		return printAllAccounts()

	case "post":
		name, err := chooseLI(account)
		if err != nil {
			return err
		}
		fs := flag.NewFlagSet("li post", flag.ExitOnError)
		text := fs.String("text", "", `post text (\n for new lines)`)
		textFile := fs.String("text-file", "", "read the text from a file, - for stdin")
		at := fs.String("at", "", `when, e.g. "tomorrow 09:00" (default now)`)
		title := fs.String("media-title", "", "title shown on the video or image")
		raw := fs.Bool("raw", false, "send text as-is (you've escaped LinkedIn's reserved characters yourself)")
		dry := fs.Bool("dry-run", false, "show the exact text that would be sent")
		pos := parse(fs, args)
		body, err := textArg(*text, *textFile)
		if err != nil {
			return err
		}
		l := &post.LinkedInOpts{Account: name, Text: body, Visibility: "PUBLIC", MediaTitle: *title, Raw: *raw}
		if len(pos) > 0 {
			l.Media = pos[0]
		}
		s := &post.Spec{Targets: []string{"linkedin"}, LinkedIn: l}
		if s.At, err = parseAt(*at); err != nil {
			return err
		}
		if *dry {
			if err := s.Validate(); err != nil {
				return err
			}
			return dryRun(s)
		}
		return submit(ctx, s)

	case "delete", "rm":
		fs := flag.NewFlagSet("li delete", flag.ExitOnError)
		yes := fs.Bool("yes", false, "skip confirmation")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr li delete POST_URN [--yes]"); err != nil {
			return err
		}
		name, err := chooseLI(account)
		if err != nil {
			return err
		}
		if !*yes && !confirm("Delete LinkedIn post "+pos[0]+" from "+name+"? This can't be undone.") {
			return errors.New("cancelled")
		}
		c, err := liClient(linkedin.ProfileName(name))
		if err != nil {
			return err
		}
		return c.Delete(ctx, pos[0])

	case "orgs":
		name, err := chooseLI(account)
		if err != nil {
			return err
		}
		c, err := liClient(linkedin.ProfileName(name))
		if err != nil {
			return err
		}
		roles, err := c.Orgs(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "PAGE\tNAME\tROLE\tSTATE")
		for _, r := range roles {
			n, _ := c.OrgName(ctx, r.Org)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Org, n, r.Role, r.State)
		}
		return w.Flush()
	}
	return fmt.Errorf("unknown li command %q (postr help)", sub)
}

func chooseLI(account string) (string, error) {
	name, err := linkedin.Resolve(account)
	if err == nil || !isTTY() {
		return name, err
	}
	accs, _ := linkedin.Accounts()
	if len(accs) < 2 {
		return "", err
	}
	labels := make([]string, len(accs))
	for i, a := range accs {
		labels[i] = fmt.Sprintf("%-10s %s", a.Name, or(a.Label, a.Author))
	}
	i := pick("Which LinkedIn account?", labels)
	if i < 0 {
		return "", errors.New("no account picked")
	}
	return accs[i].Name, nil
}
