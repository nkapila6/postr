// postr publishes posts to YouTube and LinkedIn, now or on a schedule.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/engine"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

const usage = `postr - schedule posts to YouTube, Instagram and LinkedIn from the terminal

  postr                                     interactive menu (same as postr tui)
  postr accounts                            everything you're logged in to

  postr auth youtube --account NAME         log in a channel (browser); repeat per channel
  postr auth instagram --account NAME       paste a token from Meta's app dashboard
  postr auth linkedin --account NAME        your profile (browser)
  postr auth linkedin --org --account NAME  a company page (needs Community Management)

  postr schedule [DIR] --to yt,ig,li        post a folder on a cadence (upload.md or postr.json)
        [--start "tomorrow 18:00"] [--every 24h] [--only a,b] [--yt NAME] [--ig NAME] [--li NAME]
        [--dry-run] [--yes]

  postr yt schedule [DIR] [...]             same as schedule --to yt
  postr yt upload FILE --title T [--desc D] [--tags a,b] [--at WHEN] [--privacy P]
        [--thumbnail IMG] [--captions SRT] [--playlist ID] [--category 22]
  postr yt list [-n 20] [--scheduled] [--shorts] [--privacy P]
  postr yt show|stats|delete ID
  postr yt edit ID [--title T] [--desc D] [--tags a,b] [--privacy P]
  postr yt publish ID [--at WHEN]           make public now, or (re)schedule
  postr yt thumbnail ID IMAGE
  postr yt captions ID FILE [--lang en]
  postr yt comments ID [-n 20] | reply COMMENT_ID TEXT
  postr yt playlists | playlist-create TITLE | playlist-add PLAYLIST_ID VIDEO_ID

  postr ig post FILE [FILE...] [--caption C | --caption-file F] [--at WHEN]
        [--collab a,b] [--reels-only] [--cover IMG] [--thumb-ms N] [--alt TEXT]
  postr ig list [-n 20] | quota | whoami

  postr li post [FILE] [--text T | --text-file F] [--at WHEN] [--media-title T]
  postr li delete POST_URN | orgs

  postr queue [ls] | show|rm|retry ID       Instagram/LinkedIn posts waiting for their time
  postr queue move ID... --by 1d             or --account ig:NAME [--after WHEN] --by -12h
  postr queue draft ID...                    take posts off the schedule; the scheduler skips drafts
  postr queue schedule ID... WHEN            put drafts (or any waiting post) at WHEN; YouTube follows
  postr queue pause|resume ig:NAME [--shift] hold an account's posts; --shift pushes them back on resume
  postr doctor                               logins, scheduler, tools, limits and failures at a glance
  postr gui                                  the native window (postr-gui), same queue and logins
  postr summary                              the last 7 days: posts, views and likes gained, best post
  postr queue align ig:NAME --to yt:NAME     move posts to the day the same clip goes out elsewhere
  postr run [--once] [--every 30s]          the scheduler, in the foreground
  postr daemon install|uninstall|status     the scheduler at login (macOS, Linux); install waits for a post in progress
  postr update [--force]                    update to the latest release and restart the scheduler on it
  postr config [get KEY | set KEY VALUE | reset KEY]   settings: theme, charts, images, notify, keys, start, every
  postr help [--json]                       this, or as JSON for the docs site
  postr post FILE [--now] [--dry-run]       publish a JSON post spec (several platforms at once)

  postr backup export FILE [--no-tokens]    everything, encrypted with a passphrase, for another machine
  postr backup import FILE [--with-queue] [--force] [--dry-run]

Every yt, ig and li command takes -a NAME to pick the account when you have more than one.

env:
  POSTR_YOUTUBE_CLIENT_ID/SECRET        or ~/.config/postr/client_secret.json
  POSTR_LINKEDIN_CLIENT_ID/SECRET       personal LinkedIn app (only for auth)
  POSTR_LINKEDIN_ORG_CLIENT_ID/SECRET   Community Management app (only for auth --org)
  POSTR_INSTAGRAM_APP_SECRET            optional, upgrades a short-lived Instagram token
  POSTR_YT_ACCOUNT, POSTR_IG_ACCOUNT, POSTR_LI_ACCOUNT   default accounts
  POSTR_NO_BROWSER    print login links instead of opening a browser
  POSTR_TOKEN_STORE   "file" to keep tokens in files instead of the macOS Keychain
  POSTR_HOME          state dir (default ~/.config/postr)
  POSTR_BACKUP_PASSPHRASE   for scripted backups; otherwise it's asked for, hidden
`

// set at release time with -ldflags "-X main.version=v0.1.0"
var version = "dev"

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := dispatch(ctx, os.Args[1:]); err != nil {
		if errors.Is(err, oauth.ErrReauth) {
			fmt.Fprintln(os.Stderr, "postr:", err, "(run postr auth <platform>)")
		} else {
			fmt.Fprintln(os.Stderr, "postr:", err)
		}
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string) error {
	if len(args) == 0 {
		if isTTY() {
			return cmdTUI(ctx)
		}
		fmt.Print(usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "tui":
		return cmdTUI(ctx)
	case "version", "--version":
		fmt.Println("postr", fullVersion())
		return nil
	case "auth":
		return cmdAuth(ctx, rest)
	case "post":
		return cmdPost(ctx, rest)
	case "queue":
		return cmdQueue(rest)
	case "run":
		return cmdRun(ctx, rest)
	case "config":
		return cmdConfig(rest)
	case "update":
		return cmdUpdate(ctx, rest)
	case "daemon":
		return cmdDaemon(rest)
	case "yt":
		return cmdYT(ctx, rest)
	case "ig":
		return cmdIG(ctx, rest)
	case "schedule":
		return cmdScheduleAll(ctx, rest)
	case "accounts":
		return printAllAccounts()
	case "backup":
		return cmdBackup(rest)
	case "doctor":
		return cmdDoctor(ctx)
	case "gui":
		return cmdGUI(rest)
	case "caps":
		// what this build can do, for postr-gui to check it isn't talking to an older postr
		fmt.Println(strings.Join(caps, "\n"))
		return nil
	case "summary":
		return cmdSummary()
	case "li":
		return cmdLI(ctx, rest)
	case "help", "-h", "--help":
		return printHelp(rest)
	}
	return fmt.Errorf("unknown command %q, see postr help", cmd)
}

// parse lets flags appear before or after positional args ("yt delete ID --yes"),
// which the flag package alone doesn't allow.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for {
		fs.Parse(args)
		args = fs.Args()
		if len(args) == 0 {
			return pos
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func need(pos []string, n int, what string) error {
	if len(pos) < n {
		return fmt.Errorf("usage: %s", what)
	}
	return nil
}

// --- auth ---

func cmdAuth(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("auth", flag.ExitOnError)
	org := fs.Bool("org", false, "LinkedIn: request company page scopes (needs Community Management approval)")
	account := fs.String("account", "", "YouTube: a short name for this channel, e.g. personal or work")
	fs.StringVar(account, "a", "", "same as --account")
	secretFile := fs.String("secret", "", "YouTube: path to a downloaded client_secret.json")
	page := fs.String("page", "", "LinkedIn --org: company page id, if you admin several")
	igToken := fs.String("token", "", "Instagram: access token from the Meta app dashboard (or - to read stdin)")
	pos := parse(fs, args)
	if err := need(pos, 1, "postr auth youtube|instagram|linkedin [--account NAME]"); err != nil {
		return err
	}
	switch pos[0] {
	case "youtube":
		return authYouTube(ctx, *account, *secretFile)
	case "linkedin":
		return authLinkedIn(ctx, *account, *org, *page)
	case "instagram":
		return authInstagram(ctx, *account, *igToken)
	}

	return fmt.Errorf("unknown platform %q (youtube, instagram or linkedin)", pos[0])
}

func source(name string) (*oauth.Source, error) {
	path, err := config.Path(name + ".json")
	if err != nil {
		return nil, err
	}
	return oauth.NewSource(path)
}

// authYouTube logs one channel in and remembers which channel it landed on,
// since a Google login with Brand Accounts can be any of several channels.
func authYouTube(ctx context.Context, account, secretFile string) error {
	if account == "" {
		account = "default"
	}
	id, secret, err := youtube.ClientSecret(secretFile)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Logging in %q. On Google's screen, pick the channel this name should post to.\n", account)
	tok, err := oauth.Login(ctx, youtube.Provider, id, secret)
	if err != nil {
		return err
	}
	path, err := youtube.TokenPath(account)
	if err != nil {
		return err
	}
	if err := oauth.Save(path, tok); err != nil {
		return err
	}
	c, err := youtube.Open(account)
	if err != nil {
		return err
	}
	ch, err := c.Channel(ctx)
	if err != nil {
		return fmt.Errorf("logged in, but couldn't read the channel: %w", err)
	}
	tok.Subject = ch.String()
	if err := oauth.Save(path, tok); err != nil {
		return err
	}
	fmt.Printf("%s -> %s\nsaved to %s\n", account, ch, path)
	return nil
}

func liClient(profile string) (*linkedin.Client, error) {
	src, err := source(profile)
	if err != nil {
		return nil, err
	}
	return linkedin.New(src), nil
}

func newEngine(notify bool) *engine.Engine {
	e := &engine.Engine{
		Open: func(target string) (engine.Publisher, error) {
			switch target {
			case "youtube":
				return &youtube.Publisher{}, nil
			case "instagram":
				return &instagram.Publisher{}, nil
			case "linkedin":
				return &linkedin.Publisher{Open: liClient}, nil
			}
			return nil, fmt.Errorf("no publisher for %q", target)
		},
		Guard:      dupeGuard,
		Publishing: markPublishing,
		Hold:       installing,
	}
	if notify {
		e.Notify = desktopNotify
	}
	return e
}

// --- post ---

func cmdPost(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("post", flag.ExitOnError)
	now := fs.Bool("now", false, "ignore \"at\" and publish immediately")
	dry := fs.Bool("dry-run", false, "validate and show what would be posted")
	draft := fs.Bool("draft", false, "keep it as a draft: nothing uploads, nothing posts until you schedule it")
	file := fs.String("f", "", "post spec file")
	pos := parse(fs, args)
	if *file == "" && len(pos) > 0 {
		*file = pos[0]
	}
	if *file == "" {
		return errors.New("usage: postr post FILE [--now] [--dry-run] [--draft]")
	}

	spec, err := post.Load(*file)
	if err != nil {
		return err
	}
	if *now {
		spec.At = nil
	}
	if *dry {
		return dryRun(spec)
	}

	store, err := queue.Open()
	if err != nil {
		return err
	}
	j := queue.NewJob(spec)
	if *draft {
		j.ToDraft()
		if err := store.Add(j); err != nil {
			return err
		}
		fmt.Printf("draft %s saved; postr queue schedule %s WHEN when it's ready\n", j.ID, j.ID)
		return nil
	}
	eng := newEngine(false)
	future := spec.At != nil && time.Until(*spec.At) > time.Minute

	if !future {
		perr := eng.Publish(ctx, j, nil)
		eng.Settle(j, perr)
		if err := store.Add(j); err != nil {
			return err
		}
		printResults(j)
		if perr != nil && j.Status == queue.Pending {
			fmt.Printf("job %s kept in the queue, the daemon will retry\n", j.ID)
		}
		return perr
	}

	// YouTube schedules natively, so upload now while you're at the keyboard
	// and let YouTube flip it public. Everything else waits in the queue.
	if spec.Has("youtube") && spec.YouTube.Privacy == "public" {
		log.Printf("uploading to YouTube now, it goes public at %s", spec.At.Local().Format(time.DateTime))
		if err := eng.Publish(ctx, j, []string{"youtube"}); err != nil {
			return fmt.Errorf("nothing queued: %w", err)
		}
	}
	if err := store.Add(j); err != nil {
		return err
	}
	printResults(j)
	fmt.Printf("queued job %s for %s\n", j.ID, spec.At.Local().Format(time.DateTime))
	return nil
}

func dryRun(s *post.Spec) error {
	// fake earlier results so placeholders can be previewed
	vars := map[string]string{
		"youtube.url": "https://youtu.be/VIDEO_ID", "youtube.id": "VIDEO_ID",
	}
	when := "now"
	if s.At != nil {
		when = s.At.Local().Format(time.DateTime)
	}
	fmt.Println("targets:", strings.Join(s.Targets, ", "), "| when:", when)
	if y := s.YouTube; s.Has("youtube") {
		fmt.Printf("\n[youtube] %s (%s)\n  video: %s\n", y.Title, y.Privacy, y.Media)
		if y.Thumbnail != "" {
			fmt.Println("  thumbnail:", y.Thumbnail)
		}
		fmt.Printf("  description:\n%s\n", indent(y.Description))
	}
	if g := s.Instagram; s.Has("instagram") {
		cap, err := post.Expand(g.Caption, vars)
		if err != nil {
			return err
		}
		kind := "photo"
		switch {
		case len(g.Carousel) > 0:
			kind = fmt.Sprintf("carousel of %d", len(g.Carousel))
		case post.MediaKind(g.Media) == "video":
			kind = "reel"
		}
		fmt.Printf("\n[instagram] %s to %s\n", kind, or(g.Account, "(default account)"))
		for _, m := range append([]string{g.Media}, g.Carousel...) {
			if m != "" {
				fmt.Println("  media:", m)
			}
		}
		if len(g.Collaborators) > 0 {
			fmt.Println("  collaborators:", strings.Join(g.Collaborators, ", "))
		}
		fmt.Printf("  caption:\n%s\n", indent(cap))
	}
	if l := s.LinkedIn; s.Has("linkedin") {
		text, err := post.Expand(l.Text, vars)
		if err != nil {
			return err
		}
		if !l.Raw {
			text = linkedin.Escape(text)
		}
		fmt.Printf("\n[linkedin] as %s, %s\n", or(l.Account, l.As), l.Visibility)
		if l.Media != "" {
			fmt.Printf("  %s: %s\n", post.MediaKind(l.Media), l.Media)
		}
		fmt.Printf("  commentary (as sent):\n%s\n", indent(text))
	}
	return nil
}

func indent(s string) string { return "    " + strings.ReplaceAll(s, "\n", "\n    ") }

func printResults(j *queue.Job) {
	for _, t := range post.Order {
		if r, ok := j.Results[t]; ok {
			fmt.Printf("%-9s %s\n", t, r.URL)
			for _, w := range r.Warnings {
				fmt.Printf("%-9s warning: %s\n", "", w)
			}
		}
		if e, ok := j.Errors[t]; ok {
			fmt.Printf("%-9s FAILED: %s\n", t, e)
		}
	}
}

var caps = []string{"drafts", "schedule"}

// --- queue ---

func cmdQueue(args []string) error {
	store, err := queue.Open()
	if err != nil {
		return err
	}
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	if done, err := queueMore(store, sub, args); done {
		return err
	}
	if done, err := queueDrafts(store, sub, args); done {
		return err
	}
	if sub != "ls" && len(args) == 0 {
		return fmt.Errorf("usage: postr queue %s ID", sub)
	}
	switch sub {
	case "ls":
		jobs, err := store.List()
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tSTATUS\tAT\tTARGETS\tDETAIL")
		for _, j := range jobs {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", j.ID, j.Status, j.At.Local().Format("2006-01-02 15:04"),
				strings.Join(j.Spec.Targets, ","), detail(j))
		}
		return w.Flush()
	case "show":
		jobs, err := store.List()
		if err != nil {
			return err
		}
		for _, j := range jobs {
			if strings.HasPrefix(j.ID, args[0]) {
				b, _ := json.MarshalIndent(j, "", "  ")
				fmt.Println(string(b))
				return nil
			}
		}
		return queue.ErrNotFound
	case "rm":
		return store.Remove(args[0])
	case "retry":
		return store.Edit(args[0], func(j *queue.Job) error {
			j.Retry()
			return nil
		})
	}
	return fmt.Errorf("unknown queue command %q", sub)
}

func detail(j *queue.Job) string {
	var parts []string
	for _, t := range post.Order {
		if e, ok := j.Errors[t]; ok {
			if len(e) > 60 {
				e = e[:60] + "..."
			}
			parts = append(parts, t+": "+e)
		} else if r, ok := j.Results[t]; ok {
			parts = append(parts, r.URL)
		}
	}
	return strings.Join(parts, " | ")
}

// --- run ---

func cmdRun(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	once := fs.Bool("once", false, "publish due jobs and exit")
	def, err := time.ParseDuration(settingValue("every"))
	if err != nil {
		def = 30 * time.Second
	}
	every := fs.Duration("every", def, "how often to check the queue (default from the every setting)")
	parse(fs, args)
	log.SetFlags(log.LstdFlags)

	// one scheduler at a time, or two could publish the same job
	lockPath, err := config.Path("run.lock")
	if err != nil {
		return err
	}
	unlock, err := queue.LockFile(lockPath, false)
	if errors.Is(err, queue.ErrLocked) {
		return errors.New("another postr run is already active")
	}
	if err != nil {
		return err
	}
	defer unlock()

	store, err := queue.Open()
	if err != nil {
		return err
	}
	eng := newEngine(true)
	if *once {
		return eng.Tick(ctx, store)
	}
	log.Printf("postr scheduler %s started, checking every %s", fullVersion(), *every)
	writeDaemonState()
	crashLoopGuard(store, time.Now())
	if jobs, err := store.List(); err == nil {
		desktopNotify("Scheduler running", pendingSummary(jobs, time.Now()))
	}
	go morningCheck(ctx, desktopNotify)
	defer log.Printf("postr scheduler stopped")
	go func() {
		// renew Instagram tokens and flag LinkedIn logins about to lapse, once a day
		for {
			keepAlive(ctx, desktopNotify)
			select {
			case <-time.After(24 * time.Hour):
			case <-ctx.Done():
				return
			}
		}
	}()
	return eng.Run(ctx, store, *every)
}

func confirm(prompt string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N] ", prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "y")
}
