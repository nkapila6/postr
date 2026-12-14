package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/youtube"
)

// splitAccount pulls -a/--account out of args so every yt subcommand gets it for free.
func splitAccount(args []string) (string, []string) {
	acc := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-a" || a == "--account" || a == "-account") && i+1 < len(args):
			acc = args[i+1]
			i++
		case strings.HasPrefix(a, "--account="):
			acc = strings.TrimPrefix(a, "--account=")
		case strings.HasPrefix(a, "-a="):
			acc = strings.TrimPrefix(a, "-a=")
		default:
			rest = append(rest, a)
		}
	}
	return acc, rest
}

func cmdYT(ctx context.Context, args []string) error {
	account, args := splitAccount(args)
	if len(args) == 0 {
		return errors.New("usage: postr yt <command>, see postr help")
	}
	sub, args := args[0], args[1:]

	if sub == "accounts" {
		return printAccounts()
	}
	account, err := chooseAccount(account)
	if err != nil {
		return err
	}
	if sub == "schedule" {
		return cmdSchedule(ctx, account, args)
	}
	yt, err := youtube.Open(account)
	if err != nil {
		return err
	}
	if isTTY() {
		fmt.Fprintf(os.Stderr, "%s[%s]%s\n", dim, yt.Account, reset)
	}

	switch sub {
	case "whoami":
		ch, err := yt.Channel(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%s  %s  https://youtube.com/channel/%s\n", yt.Account, ch, ch.ID)
		return nil

	case "upload":
		return cmdUpload(ctx, yt, args)

	case "list", "ls":
		fs := flag.NewFlagSet("yt list", flag.ExitOnError)
		n := fs.Int("n", 20, "how many")
		sched := fs.Bool("scheduled", false, "only videos waiting to go public")
		shorts := fs.Bool("shorts", false, "only videos 3 minutes or shorter")
		privacy := fs.String("privacy", "", "only public, unlisted or private")
		parse(fs, args)
		vids, err := yt.List(ctx, *n)
		if err != nil {
			return err
		}
		var keep []youtube.Video
		for _, v := range vids {
			if (*sched && !v.Scheduled()) || (*shorts && !v.Short()) || (*privacy != "" && v.Privacy != *privacy) {
				continue
			}
			keep = append(keep, v)
		}
		return printVideos(keep)

	case "show":
		if err := need(args, 1, "postr yt show ID"); err != nil {
			return err
		}
		v, err := yt.Video(ctx, videoID(args[0]))
		if err != nil {
			return err
		}
		fmt.Print(describe(v))
		return nil

	case "edit", "update":
		fs := flag.NewFlagSet("yt edit", flag.ExitOnError)
		title := fs.String("title", "", "new title")
		desc := fs.String("desc", "", "new description")
		tags := fs.String("tags", "", "comma separated tags, replaces existing")
		privacy := fs.String("privacy", "", "public, unlisted or private")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr yt edit ID [--title] [--desc] [--tags] [--privacy]"); err != nil {
			return err
		}
		return yt.Update(ctx, videoID(pos[0]), func(snippet, status map[string]any) {
			if *title != "" {
				snippet["title"] = *title
			}
			if *desc != "" {
				snippet["description"] = *desc
			}
			if *tags != "" {
				snippet["tags"] = splitTags(*tags)
			}
			if *privacy != "" {
				status["privacyStatus"] = *privacy
				// a pending publishAt would override the privacy we just set
				delete(status, "publishAt")
			}
		})

	case "publish":
		fs := flag.NewFlagSet("yt publish", flag.ExitOnError)
		at := fs.String("at", "", "when to go public; empty means now")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr yt publish ID [--at WHEN]"); err != nil {
			return err
		}
		return publishAt(ctx, yt, videoID(pos[0]), *at)

	case "delete", "rm":
		fs := flag.NewFlagSet("yt delete", flag.ExitOnError)
		yes := fs.Bool("yes", false, "skip typing the title (for scripts)")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr yt delete ID"); err != nil {
			return err
		}
		v, err := yt.Video(ctx, videoID(pos[0]))
		if err != nil {
			return err
		}
		if !*yes && !confirmTitle(v) {
			return errors.New("cancelled")
		}
		if err := yt.Delete(ctx, v.ID); err != nil {
			return err
		}
		fmt.Println("deleted", v.ID)
		return nil

	case "stats":
		if len(args) > 0 {
			v, err := yt.Video(ctx, videoID(args[0]))
			if err != nil {
				return err
			}
			fmt.Printf("%s\n  views %d  likes %d  comments %d\n", v.Title, v.Views, v.Likes, v.Comments)
			return nil
		}
		vids, err := yt.List(ctx, 50)
		if err != nil {
			return err
		}
		return printStats(vids)

	case "thumbnail":
		if err := need(args, 2, "postr yt thumbnail VIDEO_ID IMAGE"); err != nil {
			return err
		}
		return yt.SetThumbnail(ctx, videoID(args[0]), args[1])

	case "captions":
		fs := flag.NewFlagSet("yt captions", flag.ExitOnError)
		lang := fs.String("lang", "en", "language code")
		name := fs.String("name", "", "track name shown to viewers")
		pos := parse(fs, args)
		if err := need(pos, 2, "postr yt captions VIDEO_ID FILE [--lang en]"); err != nil {
			return err
		}
		return yt.AddCaptions(ctx, videoID(pos[0]), pos[1], *lang, *name)

	case "comments":
		fs := flag.NewFlagSet("yt comments", flag.ExitOnError)
		n := fs.Int("n", 20, "how many")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr yt comments VIDEO_ID [-n 20]"); err != nil {
			return err
		}
		cs, err := yt.Comments(ctx, videoID(pos[0]), *n)
		if err != nil {
			return err
		}
		printComments(cs)
		return nil

	case "reply":
		if err := need(args, 2, "postr yt reply COMMENT_ID TEXT"); err != nil {
			return err
		}
		return yt.Reply(ctx, args[0], strings.Join(args[1:], " "))

	case "playlists":
		pls, err := yt.Playlists(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tPRIVACY\tTITLE")
		for _, p := range pls {
			fmt.Fprintf(w, "%s\t%s\t%s\n", p.ID, p.Privacy, p.Title)
		}
		return w.Flush()

	case "playlist-create":
		fs := flag.NewFlagSet("yt playlist-create", flag.ExitOnError)
		privacy := fs.String("privacy", "private", "public, unlisted or private")
		pos := parse(fs, args)
		if err := need(pos, 1, "postr yt playlist-create TITLE [--privacy P]"); err != nil {
			return err
		}
		id, err := yt.CreatePlaylist(ctx, strings.Join(pos, " "), *privacy)
		if err != nil {
			return err
		}
		fmt.Println(id)
		return nil

	case "playlist-add":
		if err := need(args, 2, "postr yt playlist-add PLAYLIST_ID VIDEO_ID"); err != nil {
			return err
		}
		return yt.AddToPlaylist(ctx, args[0], videoID(args[1]))
	}
	return fmt.Errorf("unknown yt command %q (postr help)", sub)
}

// chooseAccount asks which channel when there are several and none was named,
// rather than failing. Scripts (no tty) still get the error telling them to pass -a.
func chooseAccount(account string) (string, error) {
	name, err := youtube.Resolve(account)
	if err == nil || !isTTY() {
		return name, err
	}
	accs, aerr := youtube.Accounts()
	if aerr != nil || len(accs) < 2 {
		return "", err
	}
	a, perr := pickAccount(accs)
	if perr != nil {
		return "", errors.New("no channel picked")
	}
	return a.Name, nil
}

// videoID accepts a bare id or any youtube.com / youtu.be link.
func videoID(s string) string {
	s = strings.TrimSpace(s)
	for _, pre := range []string{"youtu.be/", "/shorts/", "v=", "/live/"} {
		if _, after, ok := strings.Cut(s, pre); ok {
			s = after
			break
		}
	}
	if i := strings.IndexAny(s, "?&/#"); i >= 0 {
		s = s[:i]
	}
	return s
}

func splitTags(s string) []string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#")); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func printAccounts() error {
	accs, err := youtube.Accounts()
	if err != nil {
		return err
	}
	if len(accs) == 0 {
		fmt.Println("no channels yet: postr auth youtube --account NAME")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ACCOUNT\tCHANNEL")
	for _, a := range accs {
		fmt.Fprintf(w, "%s\t%s\n", a.Name, or(a.Channel, "?"))
	}
	return w.Flush()
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func status(v youtube.Video) string {
	if v.Scheduled() {
		if t, err := time.Parse(time.RFC3339, v.PublishAt); err == nil {
			return "at " + t.Local().Format("Jan 02 15:04")
		}
		return "scheduled"
	}
	return v.Privacy
}

func printVideos(vids []youtube.Video) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tSTATUS\tLEN\tVIEWS\tTITLE")
	for _, v := range vids {
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", v.ID, status(v), clock(v.Seconds), v.Views, v.Title)
	}
	return w.Flush()
}

func clock(sec int) string {
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

func describe(v youtube.Video) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nhttps://youtu.be/%s\n\n", v.Title, v.ID)
	fmt.Fprintf(&b, "status    %s\n", status(v))
	fmt.Fprintf(&b, "length    %s", clock(v.Seconds))
	if v.Short() {
		b.WriteString(" (Short length)")
	}
	fmt.Fprintf(&b, "\nuploaded  %.16s\n", strings.Replace(v.Published, "T", " ", 1))
	fmt.Fprintf(&b, "stats     %d views, %d likes, %d comments\n", v.Views, v.Likes, v.Comments)
	if len(v.Tags) > 0 {
		fmt.Fprintf(&b, "tags      %s\n", strings.Join(v.Tags, ", "))
	}
	if v.Description != "" {
		fmt.Fprintf(&b, "\n%s\n", v.Description)
	}
	return b.String()
}

func printStats(vids []youtube.Video) error {
	var views, likes, comments int64
	for _, v := range vids {
		views += v.Views
		likes += v.Likes
		comments += v.Comments
	}
	fmt.Printf("last %d uploads: %d views, %d likes, %d comments\n\n", len(vids), views, likes, comments)
	top := append([]youtube.Video(nil), vids...)
	for i := range top { // tiny n, a selection sort reads fine
		for j := i + 1; j < len(top); j++ {
			if top[j].Views > top[i].Views {
				top[i], top[j] = top[j], top[i]
			}
		}
	}
	return printVideos(top[:min(10, len(top))])
}

func printComments(cs []youtube.Comment) {
	if len(cs) == 0 {
		fmt.Println("no comments")
	}
	for _, c := range cs {
		fmt.Printf("%s  %.10s  likes %d  replies %d  [%s]\n  %s\n\n",
			c.Author, c.Published, c.Likes, c.Replies, c.ID, strings.ReplaceAll(c.Text, "\n", "\n  "))
	}
}

// confirmTitle makes deleting deliberate: you type the title (or its first word, for long ones).
func confirmTitle(v youtube.Video) bool {
	want := strings.TrimSpace(v.Title)
	if f := strings.Fields(want); len(want) > 30 && len(f) > 0 {
		want = f[0]
	}
	fmt.Fprintf(os.Stderr, "Permanently delete %q (%s, %d views)?\nType %q to confirm: ", v.Title, v.ID, v.Views, want)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line) == want
}

func publishAt(ctx context.Context, yt *youtube.Client, id, when string) error {
	var at time.Time
	if when != "" {
		t, err := folder.ParseWhen(when, time.Now())
		if err != nil {
			return err
		}
		at = t
	}
	err := yt.Update(ctx, id, func(_, st map[string]any) {
		if at.IsZero() || !at.After(time.Now()) {
			st["privacyStatus"] = "public"
			delete(st, "publishAt")
			return
		}
		// YouTube only honours publishAt on private videos
		st["privacyStatus"] = "private"
		st["publishAt"] = at.UTC().Format(time.RFC3339)
	})
	if err == nil {
		if at.After(time.Now()) {
			fmt.Printf("%s goes public %s\n", id, at.Format("Mon Jan 02 15:04"))
		} else {
			fmt.Printf("%s is public\n", id)
		}
	}
	return err
}

func cmdUpload(ctx context.Context, yt *youtube.Client, args []string) error {
	fs := flag.NewFlagSet("yt upload", flag.ExitOnError)
	title := fs.String("title", "", "title (default: from the file name)")
	desc := fs.String("desc", "", "description")
	tags := fs.String("tags", "", "comma separated tags")
	at := fs.String("at", "", `schedule, e.g. "tomorrow 18:00" (default: now)`)
	privacy := fs.String("privacy", "public", "public, unlisted or private")
	thumb := fs.String("thumbnail", "", "thumbnail image")
	caps := fs.String("captions", "", ".srt or .vtt captions")
	playlist := fs.String("playlist", "", "playlist id to add it to")
	category := fs.String("category", "22", "category id (22 People & Blogs, 28 Science & Tech, 24 Entertainment)")
	dry := fs.Bool("dry-run", false, "show what would be sent")
	pos := parse(fs, args)
	if err := need(pos, 1, "postr yt upload FILE --title T [...]"); err != nil {
		return err
	}
	it := folder.Item{File: pos[0], Path: pos[0], Title: *title, Description: *desc, Tags: splitTags(*tags),
		Privacy: *privacy, Thumbnail: *thumb, Captions: *caps, Playlist: *playlist, Category: *category}
	if it.Title == "" {
		it.Title = strings.TrimSuffix(filepath.Base(pos[0]), filepath.Ext(pos[0]))
	}
	when := time.Now()
	if *at != "" {
		t, err := folder.ParseWhen(*at, time.Now())
		if err != nil {
			return err
		}
		when = t
	}
	if *dry {
		fmt.Printf("%s -> %s\n  %q at %s, %s\n", it.Path, yt.Account, it.Title, when.Format(time.DateTime), it.Privacy)
		return nil
	}
	res, err := uploadItem(ctx, yt, it, when)
	if err != nil {
		return err
	}
	fmt.Println(res.URL)
	return nil
}

// uploadItem turns a folder item into a one-off spec and publishes it.
func uploadItem(ctx context.Context, yt *youtube.Client, it folder.Item, at time.Time) (post.Result, error) {
	s := &post.Spec{
		Targets: []string{"youtube"},
		YouTube: &post.YouTubeOpts{
			Media: it.Path, Title: it.Title, Description: it.Description, Tags: it.Tags,
			Privacy: or(it.Privacy, "public"), Category: or(it.Category, "22"),
			Thumbnail: it.Thumbnail, Captions: it.Captions, Playlist: it.Playlist,
		},
	}
	if at.After(time.Now().Add(time.Minute)) {
		s.At = &at
	}
	if err := s.Validate(); err != nil {
		return post.Result{}, err
	}
	res, err := yt.Publish(ctx, s, nil)
	for _, w := range res.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	return res, err
}

// --- schedule ---

// plan is one pending upload in a schedule run.
type plan struct {
	Item folder.Item
	At   time.Time
}

func cmdSchedule(ctx context.Context, account string, args []string) error {
	fs := flag.NewFlagSet("yt schedule", flag.ExitOnError)
	start := fs.String("start", "tomorrow 18:00", "first slot")
	every := fs.String("every", "24h", "gap between posts: 24h, 12h, 2d")
	only := fs.String("only", "", "comma separated file names (or parts of them) to include")
	privacy := fs.String("privacy", "", "override privacy for all")
	category := fs.String("category", "", "override category id for all")
	dry := fs.Bool("dry-run", false, "print the plan and stop")
	yes := fs.Bool("yes", false, "don't ask before uploading")
	pos := parse(fs, args)
	dir := "."
	if len(pos) > 0 {
		dir = pos[0]
	}
	name, err := youtube.Resolve(account)
	if err != nil {
		return err
	}
	todo, src, err := pending(dir, name, *only)
	if err != nil {
		return err
	}
	if len(todo) == 0 {
		fmt.Printf("nothing left to post to %s from %s\n", name, dir)
		return nil
	}
	first, err := folder.ParseWhen(*start, time.Now())
	if err != nil {
		return err
	}
	gap, err := folder.ParseEvery(*every)
	if err != nil {
		return err
	}
	plans := makePlans(todo, first, gap)
	for i := range plans {
		if *privacy != "" {
			plans[i].Item.Privacy = *privacy
		}
		if *category != "" {
			plans[i].Item.Category = *category
		}
	}
	fmt.Printf("%d videos from %s (%s) -> %s, every %s\n\n", len(plans), dir, src, name, *every)
	printPlan(plans)
	if *dry {
		return nil
	}
	if !*yes && !confirm(fmt.Sprintf("\nUpload %d videos to %s now?", len(plans), name)) {
		return errors.New("cancelled")
	}
	yt, err := youtube.Open(name)
	if err != nil {
		return err
	}
	return runPlans(ctx, yt, dir, plans)
}

// pending lists the folder's videos that haven't gone to this account yet.
func pending(dir, account, only string) ([]folder.Item, string, error) {
	items, src, err := folder.Load(dir)
	if err != nil {
		return nil, src, err
	}
	done := folder.ReadLog(dir, account)
	var out []folder.Item
	for _, it := range items {
		if _, ok := done[it.File]; ok {
			continue
		}
		if only != "" && !matchesAny(it.File, only) {
			continue
		}
		if it.Path == "" {
			fmt.Fprintf(os.Stderr, "skipping %s: file not found\n", it.File)
			continue
		}
		out = append(out, it)
	}
	return out, src, nil
}

func matchesAny(file, list string) bool {
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s != "" && strings.Contains(file, s) {
			return true
		}
	}
	return false
}

func makePlans(items []folder.Item, first time.Time, gap time.Duration) []plan {
	slots := folder.Slots(first, gap, len(items))
	out := make([]plan, len(items))
	for i, it := range items {
		out[i] = plan{it, slots[i]}
	}
	return out
}

func printPlan(plans []plan) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "WHEN\tFILE\tTITLE")
	for _, p := range plans {
		when := p.At.Format("Mon Jan 02 15:04")
		if !p.At.After(time.Now().Add(time.Minute)) {
			when = "now"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", when, filepath.Base(p.Item.File), p.Item.Title)
	}
	w.Flush()
}

// runPlans uploads in order and logs each success straight away,
// so a crash or Ctrl-C halfway never re-uploads what already went up.
func runPlans(ctx context.Context, yt *youtube.Client, dir string, plans []plan) error {
	done := folder.ReadLog(dir, yt.Account)
	for i, p := range plans {
		fmt.Printf("\n[%d/%d] %s\n", i+1, len(plans), p.Item.Title)
		res, err := uploadItem(ctx, yt, p.Item, p.At)
		if err != nil {
			return fmt.Errorf("%s: %w (the %d before it are saved; rerun to continue)", p.Item.File, err, i)
		}
		rec := folder.Posted{ID: res.ID, URL: res.URL, Uploaded: time.Now()}
		if p.At.After(time.Now()) {
			rec.PublishAt = p.At
		}
		done[p.Item.File] = rec
		if err := folder.WriteLog(dir, yt.Account, done); err != nil {
			return err
		}
		fmt.Println("  ", res.URL)
	}
	fmt.Printf("\ndone, log in %s\n", filepath.Join(dir, "postr-"+yt.Account+".json"))
	return nil
}
