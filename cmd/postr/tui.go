package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/youtube"
)

// cmdTUI is a menu over the same functions the subcommands use.
func cmdTUI(ctx context.Context) error {
	accs, err := youtube.Accounts()
	if err != nil {
		return err
	}
	if len(accs) == 0 {
		fmt.Println("No YouTube channel signed in yet. Run: postr auth youtube --account NAME")
		return nil
	}
	acc := accs[0]
	if def := os.Getenv("POSTR_YT_ACCOUNT"); def != "" {
		for _, a := range accs {
			if a.Name == def {
				acc = a
			}
		}
	}
	if len(accs) > 1 {
		if acc, err = pickAccount(accs); err != nil {
			return nil
		}
	}
	yt, err := youtube.Open(acc.Name)
	if err != nil {
		return err
	}

	for {
		cwd, _ := os.Getwd()
		items := []string{
			"Schedule this folder (" + filepath.Base(cwd) + ")",
			"Upload one video",
			"My videos",
			"Scheduled videos",
			"Stats",
			"Playlists",
			"Switch channel",
			"Quit",
		}
		fmt.Println()
		switch pick(fmt.Sprintf("postr  %s", or(acc.Channel, acc.Name)), items) {
		case 0:
			report(tuiSchedule(ctx, yt, cwd))
		case 1:
			report(tuiUpload(ctx, yt))
		case 2:
			report(tuiVideos(ctx, yt, false))
		case 3:
			report(tuiVideos(ctx, yt, true))
		case 4:
			vids, err := yt.List(ctx, 50)
			if err == nil {
				err = printStats(vids)
			}
			report(err)
			pause()
		case 5:
			report(tuiPlaylists(ctx, yt))
		case 6:
			if len(accs) < 2 {
				fmt.Println("only one channel signed in; add one with postr auth youtube --account NAME")
				continue
			}
			a, err := pickAccount(accs)
			if err != nil {
				continue
			}
			if c, err := youtube.Open(a.Name); err == nil {
				acc, yt = a, c
			} else {
				report(err)
			}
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
	i := pick("Which channel?", names)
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

func tuiSchedule(ctx context.Context, yt *youtube.Client, dir string) error {
	todo, src, err := pending(dir, yt.Account, "")
	if err != nil {
		return err
	}
	if len(todo) == 0 {
		fmt.Printf("Nothing left here for %s (already-posted files are tracked in postr-%s.json).\n", yt.Account, yt.Account)
		return nil
	}
	fmt.Printf("\n%d videos not yet on %s, metadata from %s.\n", len(todo), yt.Account, src)

	if pick("Which ones?", []string{"All of them", "Let me choose"}) == 1 {
		var chosen []folder.Item
		for _, it := range todo {
			if yesNo("  " + it.Title) {
				chosen = append(chosen, it)
			}
		}
		todo = chosen
		if len(todo) == 0 {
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
		def := "tomorrow 18:00"
		if first, err = folder.ParseWhen(ask("first one goes out", def), time.Now()); err != nil {
			return err
		}
	}
	privs := []string{"public", "unlisted", "private"}
	pi := pick("Visibility when it goes out?", privs)
	if pi < 0 {
		return errBack
	}

	plans := makePlans(todo, first, gap)
	for i := range plans {
		plans[i].Item.Privacy = privs[pi]
	}
	fmt.Println()
	printPlan(plans)
	last := plans[len(plans)-1].At
	fmt.Printf("\n%d uploads to %s, last one %s.\n", len(plans), yt.Account, last.Format("Mon Jan 02 15:04"))
	if !yesNo("Start uploading?") {
		return errBack
	}
	return runPlans(ctx, yt, dir, plans)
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
