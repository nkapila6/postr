package main

import (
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
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

// dest is one platform + account a folder is being scheduled to.
type dest struct {
	Platform string // youtube, instagram, linkedin
	Account  string
}

func (d dest) short() string {
	return map[string]string{"youtube": "yt", "instagram": "ig", "linkedin": "li"}[d.Platform] + ":" + d.Account
}

// logKey keeps the original postr-<account>.json name for YouTube so earlier logs still count.
func (d dest) logKey() string {
	if d.Platform == "youtube" {
		return d.Account
	}
	return map[string]string{"instagram": "ig", "linkedin": "li"}[d.Platform] + "-" + d.Account
}

// slot is one item's time and the destinations it still needs.
type slot struct {
	Item  folder.Item
	At    time.Time
	Dests []dest
}

type schedOpts struct {
	start, every, only, privacy, category string
	dry, yes                              bool
}

func cmdScheduleAll(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("schedule", flag.ExitOnError)
	to := fs.String("to", "yt", "platforms: yt, ig, li, comma separated")
	ytAcc := fs.String("yt", "", "YouTube account")
	igAcc := fs.String("ig", "", "Instagram account")
	liAcc := fs.String("li", "", "LinkedIn account")
	o := schedOpts{}
	fs.StringVar(&o.start, "start", "tomorrow 18:00", `first slot, or "best" for each account's best hours from tomorrow`)
	fs.StringVar(&o.every, "every", "24h", "gap between posts: 24h, 12h, 2d")
	fs.StringVar(&o.only, "only", "", "comma separated file names (or parts of them) to include")
	fs.StringVar(&o.privacy, "privacy", "", "YouTube: override privacy for all")
	fs.StringVar(&o.category, "category", "", "YouTube: override category id for all")
	fs.BoolVar(&o.dry, "dry-run", false, "print the plan and stop")
	fs.BoolVar(&o.yes, "yes", false, "don't ask before starting")
	pos := parse(fs, args)
	dir := "."
	if len(pos) > 0 {
		dir = pos[0]
	}
	dests, err := resolveDests(*to, *ytAcc, *igAcc, *liAcc)
	if err != nil {
		return err
	}
	return scheduleFolder(ctx, dir, dests, o)
}

func resolveDests(to, ytAcc, igAcc, liAcc string) ([]dest, error) {
	var out []dest
	for _, p := range strings.Split(to, ",") {
		switch strings.TrimSpace(strings.ToLower(p)) {
		case "yt", "youtube":
			a, err := chooseAccount(ytAcc)
			if err != nil {
				return nil, err
			}
			out = append(out, dest{"youtube", a})
		case "ig", "instagram", "insta":
			a, err := chooseIG(igAcc)
			if err != nil {
				return nil, err
			}
			out = append(out, dest{"instagram", a})
		case "li", "linkedin":
			a, err := chooseLI(liAcc)
			if err != nil {
				return nil, err
			}
			out = append(out, dest{"linkedin", a})
		case "":
		default:
			return nil, fmt.Errorf("unknown platform %q (yt, ig, li)", p)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no platforms given (--to yt,ig,li)")
	}
	return out, nil
}

func scheduleFolder(ctx context.Context, dir string, dests []dest, o schedOpts) error {
	slots, src, err := planFolder(dir, dests, o.only)
	if err != nil {
		return err
	}
	if len(slots) == 0 {
		fmt.Println("nothing left to post from", dir)
		return nil
	}
	gap, err := folder.ParseEvery(o.every)
	if err != nil {
		return err
	}
	times, note, err := slotTimes(ctx, o.start, gap, slots, true)
	if err != nil {
		return err
	}
	if note != "" {
		fmt.Println(note)
	}
	for i := range slots {
		slots[i].At = times[i]
		if o.privacy != "" {
			slots[i].Item.Privacy = o.privacy
		}
		if o.category != "" {
			slots[i].Item.Category = o.category
		}
	}
	fmt.Printf("%d posts from %s (%s), every %s\n\n", len(slots), dir, src, o.every)
	printSlots(slots)
	if o.dry {
		return nil
	}
	if !o.yes && !confirm(fmt.Sprintf("\nGo ahead with %d posts?", len(slots))) {
		return errors.New("cancelled")
	}
	return runSlots(ctx, dir, slots)
}

// planFolder lists the folder's items with the destinations each still needs.
func planFolder(dir string, dests []dest, only string) ([]slot, string, error) {
	items, src, err := folder.Load(dir)
	if err != nil {
		return nil, src, err
	}
	// the log lives next to the clips, so ep04 and ep04/reels read the same one
	type logKey struct {
		dir string
		d   dest
	}
	logs := map[logKey]map[string]folder.Posted{}
	logFor := func(it folder.Item, d dest) map[string]folder.Posted {
		k := logKey{clipDir(dir, it), d}
		if logs[k] == nil {
			logs[k] = folder.ReadLog(k.dir, d.logKey())
		}
		return logs[k]
	}
	var out []slot
	for _, it := range items {
		if only != "" && !matchesAny(it.File, only) {
			continue
		}
		if it.Path == "" {
			fmt.Fprintf(os.Stderr, "skipping %s: file not found\n", it.File)
			continue
		}
		var need []dest
		for _, d := range dests {
			if _, done := logFor(it, d)[it.File]; done {
				continue
			}
			if d.Platform == "youtube" && it.Title == "" {
				continue // no YouTube block for this one
			}
			need = append(need, d)
		}
		if len(need) > 0 {
			out = append(out, slot{Item: it, Dests: need})
		}
	}
	return out, src, nil
}

// clipDir is where an item's folder log lives: next to its video, whichever
// folder postr was started in.
func clipDir(dir string, it folder.Item) string {
	if it.Path != "" {
		return filepath.Dir(it.Path)
	}
	return dir
}

func slotSpec(d dest, s slot) *post.Spec {
	spec := &post.Spec{Targets: []string{d.Platform}}
	switch d.Platform {
	case "instagram":
		spec.Instagram = &post.InstagramOpts{Account: d.Account, Media: s.Item.Path,
			Caption: s.Item.Caption(), Collaborators: s.Item.Collaborators, FirstComment: s.Item.FirstComment}
	case "linkedin":
		spec.LinkedIn = &post.LinkedInOpts{Account: d.Account, Media: s.Item.Path,
			Text: s.Item.Post(), Visibility: "PUBLIC"}
	case "youtube":
		spec.YouTube = &post.YouTubeOpts{Account: d.Account, Media: s.Item.Path, Title: s.Item.Title,
			Description: s.Item.Description, Tags: s.Item.Tags}
	}
	return spec
}

// slotDupes lists clips that are already queued or posted for the same account.
func slotDupes(ctx context.Context, slots []slot) []string {
	store, err := queue.Open()
	if err != nil {
		return nil
	}
	jobs, _ := store.List()
	var out []string
	for _, s := range slots {
		for _, d := range s.Dests {
			if d.Platform == "youtube" {
				continue // the folder log already covers YouTube
			}
			out = append(out, liveDupes(ctx, jobs, slotSpec(d, s), "")...)
		}
	}
	return out
}

func printSlots(slots []slot) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "WHEN\tTO\tFILE\tTITLE")
	for _, s := range slots {
		when := s.At.Format("Mon Jan 02 15:04")
		if !s.At.After(time.Now().Add(time.Minute)) {
			when = "now"
		}
		var to []string
		for _, d := range s.Dests {
			to = append(to, d.short())
		}
		title := s.Item.Title
		if title == "" {
			title, _, _ = strings.Cut(s.Item.Caption(), "\n")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%.60s\n", when, strings.Join(to, " "), filepath.Base(s.Item.File), title)
	}
	w.Flush()
	if d := slotDupes(context.Background(), slots); len(d) > 0 {
		fmt.Printf("\nlooks like some of these are already queued or posted:\n")
		for _, l := range d {
			fmt.Println("  " + l)
		}
	}
	if notes := slotNotes(slots); len(notes) > 0 {
		fmt.Printf("\nworth a look before posting:\n")
		for _, c := range notes {
			fmt.Println("  " + c.text)
		}
	}
}

// runSlots uploads YouTube now (YouTube publishes at the slot by itself) and puts
// Instagram and LinkedIn in the queue for the scheduler. Each success is logged
// straight away so a rerun picks up where this one stopped.
func runSlots(ctx context.Context, dir string, slots []slot) error {
	yts := map[string]*youtube.Client{}
	store, err := queue.Open()
	if err != nil {
		return err
	}
	queued := 0
	for i, s := range slots {
		fmt.Printf("\n[%d/%d] %s\n", i+1, len(slots), filepath.Base(s.Item.File))
		for _, d := range s.Dests {
			rec, err := postOne(ctx, store, yts, d, s)
			if err != nil {
				return fmt.Errorf("%s %s: %w (everything before it is saved; rerun to continue)", d.short(), s.Item.File, err)
			}
			ld := clipDir(dir, s.Item)
			log := folder.ReadLog(ld, d.logKey())
			log[s.Item.File] = rec
			if err := folder.WriteLog(ld, d.logKey(), log); err != nil {
				return err
			}
			if rec.URL == "" {
				queued++
				fmt.Printf("  %-14s queued for %s (job %s)\n", d.short(), s.At.Format("Mon Jan 02 15:04"), rec.ID)
			} else {
				fmt.Printf("  %-14s %s\n", d.short(), rec.URL)
			}
		}
	}
	if queued > 0 {
		warnNoDaemon()
	}
	return nil
}

func postOne(ctx context.Context, store *queue.Store, yts map[string]*youtube.Client, d dest, s slot) (folder.Posted, error) {
	rec := folder.Posted{Uploaded: time.Now()}
	if s.At.After(time.Now()) {
		rec.PublishAt = s.At
	}
	if d.Platform == "youtube" {
		yt, ok := yts[d.Account]
		if !ok {
			var err error
			if yt, err = youtube.Open(d.Account); err != nil {
				return rec, err
			}
			yts[d.Account] = yt
		}
		res, err := uploadItem(ctx, yt, s.Item, s.At)
		rec.ID, rec.URL = res.ID, res.URL
		return rec, err
	}

	spec := slotSpec(d, s)
	if err := spec.Validate(); err != nil {
		return rec, err
	}
	j := queue.NewJob(spec)
	if s.At.After(time.Now().Add(time.Minute)) {
		at := s.At
		spec.At, j.At = &at, at
		j.Spec = *spec
		rec.ID = j.ID
		return rec, store.Add(j)
	}
	// due now: publish while we're here instead of waiting for the scheduler
	eng := newEngine(false)
	perr := eng.Publish(ctx, j, nil)
	eng.Settle(j, perr)
	if err := store.Add(j); err != nil {
		return rec, err
	}
	if perr != nil {
		return rec, perr
	}
	r := j.Results[d.Platform]
	rec.ID, rec.URL = r.ID, r.URL
	return rec, nil
}

// keepAlive renews Instagram tokens and warns about LinkedIn logins running out.
// The scheduler runs it daily so rarely used accounts don't lapse.
func keepAlive(ctx context.Context, notify func(title, msg string)) {
	igs, _ := instagram.Accounts()
	for _, a := range igs {
		c, err := instagram.Open(a.Name)
		if err == nil {
			err = c.KeepAlive(ctx)
		}
		if err != nil {
			notify("Instagram login", fmt.Sprintf("%s: %v. Run postr auth instagram --account %s", a.Name, err, a.Name))
		}
	}
	for _, msg := range expiringSoon(5 * 24 * time.Hour) {
		notify("LinkedIn login", msg+". Run postr auth linkedin again.")
	}
}

// slotTimes works out when each slot goes out: start, then one every gap.
// start "best" keeps the gap's days but uses the hours the destination's
// past posts did best at, from tomorrow; note says whose and which hours.
func slotTimes(ctx context.Context, start string, gap time.Duration, slots []slot, fetch bool) ([]time.Time, string, error) {
	now := time.Now()
	if !isBest(start) {
		first, err := folder.ParseWhen(start, now)
		if err != nil {
			return nil, "", err
		}
		return folder.Slots(first, gap, len(slots)), "", nil
	}
	tomorrow := now.AddDate(0, 0, 1)
	var dests []dest
	if len(slots) > 0 {
		dests = slots[0].Dests
	}
	d, hours := bestFor(ctx, dests, fetch)
	if len(hours) == 0 {
		first := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 18, 0, 0, 0, now.Location())
		return folder.Slots(first, gap, len(slots)), "best times: not enough past posts at the same hour yet, using 18:00", nil
	}
	k := 1
	if gap < 24*time.Hour {
		k = max(1, int((24*time.Hour+gap/2)/gap))
	}
	note := fmt.Sprintf("best times from %s: %s", d.short(), hoursLabel(hours, k))
	return bestSlots(tomorrow, gap, len(slots), hours, now), note, nil
}
