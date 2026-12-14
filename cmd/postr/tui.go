package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/linkedin"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/youtube"
)

// cmdTUI is a menu over the same functions the subcommands use.
func cmdTUI(ctx context.Context) error {
	yts, _ := youtube.Accounts()
	igs, _ := instagram.Accounts()
	lis, _ := linkedin.Accounts()
	if len(yts)+len(igs)+len(lis) == 0 {
		fmt.Println("Nothing logged in yet. Start with one of:")
		fmt.Println("  postr auth youtube --account NAME")
		fmt.Println("  postr auth instagram --account NAME")
		fmt.Println("  postr auth linkedin --account NAME")
		return nil
	}
	var yt *youtube.Client // opened on first use, then kept until you switch
	useYT := func() (*youtube.Client, error) {
		if yt != nil {
			return yt, nil
		}
		name, err := chooseAccount("")
		if err != nil {
			return nil, err
		}
		yt, err = youtube.Open(name)
		return yt, err
	}

	for {
		cwd, _ := os.Getwd()
		header := "postr"
		if yt != nil {
			header += "  (YouTube: " + yt.Account + ")"
		}
		items := []string{
			"Schedule this folder (" + filepath.Base(cwd) + ")",
			"Post to Instagram",
			"Post to LinkedIn",
			"YouTube: upload one video",
			"YouTube: my videos",
			"YouTube: scheduled videos",
			"YouTube: stats",
			"YouTube: playlists",
			"YouTube: switch channel",
			"Instagram: recent posts",
			"Queue (Instagram and LinkedIn posts waiting to go out)",
			"Accounts",
			"Quit",
		}
		fmt.Println()
		choice := pick(header, items)
		withYT := func(f func(*youtube.Client) error) {
			c, err := useYT()
			if err == nil {
				err = f(c)
			}
			report(err)
		}
		switch choice {
		case 0:
			report(tuiSchedule(ctx, cwd))
		case 1:
			report(tuiPostIG(ctx))
		case 2:
			report(tuiPostLI(ctx))
		case 3:
			withYT(func(c *youtube.Client) error { return tuiUpload(ctx, c) })
		case 4:
			withYT(func(c *youtube.Client) error { return tuiVideos(ctx, c, false) })
		case 5:
			withYT(func(c *youtube.Client) error { return tuiVideos(ctx, c, true) })
		case 6:
			withYT(func(c *youtube.Client) error {
				vids, err := c.List(ctx, 50)
				if err == nil {
					err = printStats(vids)
				}
				pause()
				return err
			})
		case 7:
			withYT(func(c *youtube.Client) error { return tuiPlaylists(ctx, c) })
		case 8:
			yt = nil
			withYT(func(*youtube.Client) error { return nil })
		case 9:
			report(cmdIG(ctx, []string{"list", "-n", "15"}))
			pause()
		case 10:
			report(cmdQueue(nil))
			pause()
		case 11:
			report(printAllAccounts())
			pause()
		default:
			return nil
		}
	}
}

func report(err error) {
	if err != nil && !errors.Is(err, errBack) {
		fmt.Fprintln(os.Stderr, "error:", err)
	}
}

var errBack = errors.New("back")

func pickAccount(accs []youtube.Account) (youtube.Account, error) {
	names := make([]string, len(accs))
	for i, a := range accs {
		names[i] = fmt.Sprintf("%-10s %s", a.Name, a.Channel)
	}
	i := pick("Which YouTube channel?", names)
	if i < 0 {
		return youtube.Account{}, errBack
	}
	return accs[i], nil
}

var cadences = []struct {
	label string
	every time.Duration
}{
	{"once a day", 24 * time.Hour},
	{"twice a day (every 12h)", 12 * time.Hour},
	{"three a day (every 8h)", 8 * time.Hour},
	{"every other day", 48 * time.Hour},
	{"twice a week (every 3.5 days)", 84 * time.Hour},
	{"once a week", 7 * 24 * time.Hour},
	{"all at once, now", 0},
}

func tuiSchedule(ctx context.Context, dir string) error {
	// offer only platforms with a login
	var options []string
	var codes []string
	if a, _ := youtube.Accounts(); len(a) > 0 {
		options, codes = append(options, "YouTube"), append(codes, "yt")
	}
	if a, _ := instagram.Accounts(); len(a) > 0 {
		options, codes = append(options, "Instagram"), append(codes, "ig")
	}
	if a, _ := linkedin.Accounts(); len(a) > 0 {
		options, codes = append(options, "LinkedIn"), append(codes, "li")
	}
	var to []string
	if len(options) == 1 {
		to = codes
	} else {
		fmt.Println("Where should this folder go?")
		for i, o := range options {
			if yesNo("  " + o) {
				to = append(to, codes[i])
			}
		}
	}
	if len(to) == 0 {
		return errBack
	}
	dests, err := resolveDests(strings.Join(to, ","), "", "", "")
	if err != nil {
		return err
	}
	slots, src, err := planFolder(dir, dests, "")
	if err != nil {
		return err
	}
	if len(slots) == 0 {
		fmt.Println("Nothing left to post from here (what's done is tracked in the postr-*.json files).")
		return nil
	}
	fmt.Printf("\n%d videos still to post, text from %s.\n", len(slots), src)

	if pick("Which ones?", []string{"All of them", "Let me choose"}) == 1 {
		var keep []slot
		for _, s := range slots {
			t := s.Item.Title
			if t == "" {
				t = filepath.Base(s.Item.File)
			}
			if yesNo("  " + t) {
				keep = append(keep, s)
			}
		}
		slots = keep
		if len(slots) == 0 {
			return errBack
		}
	}

	labels := make([]string, len(cadences)+1)
	for i, c := range cadences {
		labels[i] = c.label
	}
	labels[len(cadences)] = "custom gap..."
	ci := pick("How often?", labels)
	if ci < 0 {
		return errBack
	}
	var gap time.Duration
	if ci == len(cadences) {
		if gap, err = folder.ParseEvery(ask("gap (e.g. 6h, 36h, 3d)", "24h")); err != nil {
			return err
		}
	} else {
		gap = cadences[ci].every
	}
	first := time.Now()
	if gap > 0 {
		if first, err = folder.ParseWhen(ask("first one goes out", "tomorrow 18:00"), time.Now()); err != nil {
			return err
		}
	}
	privacy := "public"
	if strings.Contains(strings.Join(to, ","), "yt") {
		privs := []string{"public", "unlisted", "private"}
		pi := pick("YouTube visibility when it goes out?", privs)
		if pi < 0 {
			return errBack
		}
		privacy = privs[pi]
	}
	for i := range slots {
		slots[i].At = first.Add(time.Duration(i) * gap)
		slots[i].Item.Privacy = privacy
	}
	fmt.Println()
	printSlots(slots)
	fmt.Println()
	if strings.Contains(strings.Join(to, ","), "yt") {
		fmt.Println("YouTube uploads now and goes public at each slot by itself.")
	}
	if strings.Contains(strings.Join(to, ","), "ig") || strings.Contains(strings.Join(to, ","), "li") {
		fmt.Println("Instagram and LinkedIn wait in the queue; the scheduler posts them at each slot while this Mac is on.")
	}
	if !yesNo("Go ahead?") {
		return errBack
	}
	return runSlots(ctx, dir, slots)
}

// tuiPostIG walks through one Instagram post.
func tuiPostIG(ctx context.Context) error {
	name, err := chooseIG("")
	if err != nil {
		return err
	}
	files := strings.Fields(ask("file (several, space separated, for a carousel)", ""))
	if len(files) == 0 {
		return errBack
	}
	fmt.Println("caption: one line here, \\n for new lines (or use postr ig post --caption-file)")
	caption := unescape(ask("caption", ""))
	g := &post.InstagramOpts{Account: name, Caption: caption, Collaborators: usernames(ask("collaborators (usernames, comma separated)", ""))}
	if len(files) > 1 {
		g.Carousel = files
	} else {
		g.Media = files[0]
	}
	s := &post.Spec{Targets: []string{"instagram"}, Instagram: g}
	if s.At, err = parseAt(ask("when", "now")); err != nil {
		return err
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if !yesNo(fmt.Sprintf("Post to Instagram %s?", name)) {
		return errBack
	}
	return submit(ctx, s)
}

func tuiPostLI(ctx context.Context) error {
	name, err := chooseLI("")
	if err != nil {
		return err
	}
	fmt.Println("text: one line here, \\n for new lines (or use postr li post --text-file)")
	text := unescape(ask("text", ""))
	l := &post.LinkedInOpts{Account: name, Text: text, Visibility: "PUBLIC", Media: ask("image or video (optional)", "")}
	s := &post.Spec{Targets: []string{"linkedin"}, LinkedIn: l}
	if s.At, err = parseAt(ask("when", "now")); err != nil {
		return err
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if !yesNo(fmt.Sprintf("Post to LinkedIn as %s?", name)) {
		return errBack
	}
	return submit(ctx, s)
}

func tuiUpload(ctx context.Context, yt *youtube.Client) error {
	path := ask("video file", "")
	if path == "" {
		return errBack
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	it := folder.Item{File: path, Path: path}
	it.Title = ask("title", "")
	if it.Title == "" {
		return errors.New("a title is required")
	}
	it.Description = ask("description (one line, edit later for more)", "")
	it.Tags = splitTags(ask("tags, comma separated", ""))
	it.Privacy = []string{"public", "unlisted", "private"}[max(0, pick("Visibility", []string{"public", "unlisted", "private"}))]
	when, err := folder.ParseWhen(ask("when", "now"), time.Now())
	if err != nil {
		return err
	}
	if !yesNo(fmt.Sprintf("Upload %q to %s?", it.Title, yt.Account)) {
		return errBack
	}
	res, err := uploadItem(ctx, yt, it, when)
	if err == nil {
		fmt.Println(res.URL)
	}
	return err
}

func tuiVideos(ctx context.Context, yt *youtube.Client, scheduledOnly bool) error {
	for {
		vids, err := yt.List(ctx, 50)
		if err != nil {
			return err
		}
		var shown []youtube.Video
		var labels []string
		for _, v := range vids {
			if scheduledOnly && !v.Scheduled() {
				continue
			}
			shown = append(shown, v)
			labels = append(labels, fmt.Sprintf("%-16s %6s  %s", status(v), clock(v.Seconds), v.Title))
		}
		if len(shown) == 0 {
			fmt.Println("nothing here")
			return nil
		}
		i := pick("Pick a video", labels)
		if i < 0 {
			return nil
		}
		if err := tuiVideo(ctx, yt, shown[i].ID); err != nil && !errors.Is(err, errBack) {
			report(err)
		}
	}
}

func tuiVideo(ctx context.Context, yt *youtube.Client, id string) error {
	for {
		v, err := yt.Video(ctx, id)
		if err != nil {
			return err
		}
		fmt.Println()
		fmt.Print(describe(v))
		fmt.Println()
		acts := []string{"Edit title", "Edit description", "Edit tags", "Change visibility",
			"Publish now", "Reschedule", "Comments", "Add captions", "Set thumbnail", "Add to playlist", "Delete", "Back"}
		switch acts[max(0, min(len(acts)-1, pickOr(acts)))] {
		case "Edit title":
			if t := ask("new title", v.Title); t != v.Title {
				report(yt.Update(ctx, id, func(sn, _ map[string]any) { sn["title"] = t }))
			}
		case "Edit description":
			fmt.Println("one line here; \\n becomes a new line. For long text use: postr yt edit ID --desc \"$(cat file)\"")
			if d := ask("new description", ""); d != "" {
				d = unescape(d)
				report(yt.Update(ctx, id, func(sn, _ map[string]any) { sn["description"] = d }))
			}
		case "Edit tags":
			if t := ask("tags, comma separated (replaces all)", ""); t != "" {
				report(yt.Update(ctx, id, func(sn, _ map[string]any) { sn["tags"] = splitTags(t) }))
			}
		case "Change visibility":
			privs := []string{"public", "unlisted", "private"}
			if i := pick("Visibility", privs); i >= 0 {
				report(yt.Update(ctx, id, func(_, st map[string]any) {
					st["privacyStatus"] = privs[i]
					delete(st, "publishAt")
				}))
			}
		case "Publish now":
			if yesNo("Make it public now?") {
				report(publishAt(ctx, yt, id, ""))
			}
		case "Reschedule":
			if w := ask("go public at", "tomorrow 18:00"); w != "" {
				report(publishAt(ctx, yt, id, w))
			}
		case "Comments":
			cs, err := yt.Comments(ctx, id, 20)
			if err != nil {
				report(err)
				continue
			}
			printComments(cs)
			if len(cs) > 0 && yesNo("Reply to one?") {
				labels := make([]string, len(cs))
				for i, c := range cs {
					labels[i] = fmt.Sprintf("%s: %.60s", c.Author, c.Text)
				}
				if i := pick("Which comment?", labels); i >= 0 {
					if t := ask("reply", ""); t != "" {
						report(yt.Reply(ctx, cs[i].ID, t))
					}
				}
			}
		case "Add captions":
			if f := ask(".srt or .vtt file", ""); f != "" {
				report(yt.AddCaptions(ctx, id, f, ask("language", "en"), ""))
			}
		case "Set thumbnail":
			if f := ask("image file", ""); f != "" {
				report(yt.SetThumbnail(ctx, id, f))
			}
		case "Add to playlist":
			pls, err := yt.Playlists(ctx)
			if err != nil {
				report(err)
				continue
			}
			labels := make([]string, len(pls))
			for i, p := range pls {
				labels[i] = p.Title
			}
			if i := pick("Playlist", labels); i >= 0 {
				report(yt.AddToPlaylist(ctx, pls[i].ID, id))
			}
		case "Delete":
			if confirmTitle(v) {
				if err := yt.Delete(ctx, id); err != nil {
					return err
				}
				fmt.Println("deleted")
				return nil
			}
			fmt.Println("not deleted")
		default:
			return nil
		}
	}
}

// pickOr maps "back" to the last option so a switch can treat it like a choice.
func pickOr(opts []string) int {
	if i := pick("What now?", opts); i >= 0 {
		return i
	}
	return len(opts) - 1
}

func unescape(s string) string {
	out := []rune{}
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		if r[i] == '\\' && i+1 < len(r) && r[i+1] == 'n' {
			out = append(out, '\n')
			i++
			continue
		}
		out = append(out, r[i])
	}
	return string(out)
}

func tuiPlaylists(ctx context.Context, yt *youtube.Client) error {
	pls, err := yt.Playlists(ctx)
	if err != nil {
		return err
	}
	labels := []string{"+ New playlist"}
	for _, p := range pls {
		labels = append(labels, fmt.Sprintf("%-9s %s", p.Privacy, p.Title))
	}
	i := pick("Playlists", labels)
	switch {
	case i < 0:
		return nil
	case i == 0:
		t := ask("title", "")
		if t == "" {
			return errBack
		}
		privs := []string{"public", "unlisted", "private"}
		id, err := yt.CreatePlaylist(ctx, t, privs[max(0, pick("Visibility", privs))])
		if err == nil {
			fmt.Println("created", id)
		}
		return err
	}
	fmt.Printf("%s\nhttps://youtube.com/playlist?list=%s\n", pls[i-1].Title, pls[i-1].ID)
	pause()
	return nil
}
