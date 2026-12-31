package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/queue"
)

// normAcct turns "ig:podcast" or "instagram:podcast" into "instagram:podcast".
func normAcct(s string) (string, error) {
	p, name, ok := strings.Cut(s, ":")
	if !ok || name == "" {
		return "", fmt.Errorf("%q: use platform:account, like ig:podcast", s)
	}
	switch strings.ToLower(p) {
	case "ig", "instagram":
		p = "instagram"
	case "li", "linkedin":
		p = "linkedin"
	case "yt", "youtube":
		p = "youtube"
	default:
		return "", fmt.Errorf("%q: unknown platform %q", s, p)
	}
	return p + ":" + name, nil
}

// parseShift reads "1d", "-12h", "90m".
func parseShift(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var d int
		if _, err := fmt.Sscan(n, &d); err != nil {
			return 0, fmt.Errorf("%q: like 1d, -12h or 90m", s)
		}
		return time.Duration(d) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q: like 1d, -12h or 90m", s)
	}
	return d, nil
}

// shiftJobs moves waiting jobs by d. pick decides which.
func shiftJobs(store *queue.Store, d time.Duration, pick func(*queue.Job) bool) (int, error) {
	var moved []*queue.Job
	busy := goingOut()
	err := store.Update(func(jobs []*queue.Job) ([]*queue.Job, error) {
		for _, j := range jobs {
			if j.Status == queue.Pending && j.ID != busy && pick(j) {
				j.At, j.NextTry, j.Updated = j.At.Add(d), time.Time{}, time.Now()
				moved = append(moved, j)
			}
		}
		return jobs, nil
	})
	if err == nil {
		// the queue moved; YouTube already holds some of these, so tell it too
		for _, w := range retimeMoved(moved) {
			log.Println("warning:", w)
		}
	}
	return len(moved), err
}

func ofAccount(acct string) func(*queue.Job) bool {
	return func(j *queue.Job) bool { return slices.Contains(j.Accounts(), acct) }
}

// queueMore handles pause, resume and move. It reports whether sub was one of them.
func queueMore(store *queue.Store, sub string, args []string) (bool, error) {
	switch sub {
	case "pause":
		if len(args) != 1 {
			return true, errors.New("usage: postr queue pause ig:ACCOUNT")
		}
		a, err := normAcct(args[0])
		if err != nil {
			return true, err
		}
		if _, err := queue.SetPaused(a, true); err != nil {
			return true, err
		}
		fmt.Printf("%s paused: its queued posts wait until postr queue resume %s\n", a, args[0])
		return true, nil
	case "resume":
		fs := flag.NewFlagSet("queue resume", flag.ExitOnError)
		shift := fs.Bool("shift", false, "push its waiting posts later by however long it was paused")
		pos := parse(fs, args)
		if len(pos) != 1 {
			return true, errors.New("usage: postr queue resume ig:ACCOUNT [--shift]")
		}
		a, err := normAcct(pos[0])
		if err != nil {
			return true, err
		}
		since, err := queue.SetPaused(a, false)
		if err != nil {
			return true, err
		}
		if since.IsZero() {
			fmt.Printf("%s wasn't paused\n", a)
			return true, nil
		}
		if *shift {
			d := time.Since(since).Round(time.Minute)
			n, err := shiftJobs(store, d, ofAccount(a))
			if err != nil {
				return true, err
			}
			fmt.Printf("%s resumed, %d post(s) pushed back %s\n", a, n, d)
			return true, nil
		}
		fmt.Printf("%s resumed; anything overdue goes out on the next check\n", a)
		return true, nil
	case "align":
		fs := flag.NewFlagSet("queue align", flag.ExitOnError)
		to := fs.String("to", "", "line up with this account's dates (yt:NAME)")
		yes := fs.Bool("yes", false, "don't ask")
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			return true, errors.New("usage: postr queue align ig:ACCOUNT --to yt:ACCOUNT")
		}
		fs.Parse(args[1:])
		if *to == "" {
			return true, errors.New("usage: postr queue align ig:ACCOUNT --to yt:ACCOUNT")
		}
		a, err := normAcct(args[0])
		if err != nil {
			return true, err
		}
		t, err := normAcct(*to)
		if err != nil {
			return true, err
		}
		jobs, err := store.List()
		if err != nil {
			return true, err
		}
		plan := alignPlan(jobs, slices.DeleteFunc(slices.Clone(jobs), func(j *queue.Job) bool { return !ofAccount(a)(j) }), t)
		if len(plan) == 0 {
			fmt.Println("nothing to move: no waiting post has its clip on " + accountLabel(t) + " on another day")
			return true, nil
		}
		for _, j := range jobs {
			if at, ok := plan[j.ID]; ok {
				fmt.Printf("  %s  %s -> %s\n", j.ID[:8], j.At.Local().Format("Mon Jan 02 15:04"), at.Format("Mon Jan 02 15:04"))
			}
		}
		if d := sameDay(jobs, plan, a); len(d) > 0 {
			fmt.Printf("\nheads up, %s would post more than its busiest day now on: %s\n", accountLabel(a), strings.Join(d, ", "))
		}
		if !*yes && !confirm(fmt.Sprintf("\nMove %d post(s)?", len(plan))) {
			return true, errors.New("cancelled")
		}
		if err := applyAlign(store, plan); err != nil {
			return true, err
		}
		fmt.Printf("moved %d post(s)\n", len(plan))
		return true, nil
	case "move":
		fs := flag.NewFlagSet("queue move", flag.ExitOnError)
		by := fs.String("by", "", "how far: 1d, -12h, 90m")
		acct := fs.String("account", "", "every waiting post of this account (ig:NAME)")
		after := fs.String("after", "", "with --account, only posts after this time")
		ids := parse(fs, args)
		d, err := parseShift(*by)
		if err != nil {
			return true, err
		}
		var pick func(*queue.Job) bool
		switch {
		case *acct != "":
			a, err := normAcct(*acct)
			if err != nil {
				return true, err
			}
			from := time.Time{}
			if *after != "" {
				if from, err = folder.ParseWhen(*after, time.Now()); err != nil {
					return true, err
				}
			}
			pick = func(j *queue.Job) bool { return ofAccount(a)(j) && j.At.After(from) }
		case len(ids) > 0:
			pick = func(j *queue.Job) bool {
				return slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(j.ID, id) })
			}
		default:
			return true, errors.New("usage: postr queue move ID... --by 1d, or --account ig:NAME [--after WHEN] --by 1d")
		}
		n, err := shiftJobs(store, d, pick)
		if err == nil {
			fmt.Printf("moved %d post(s) by %s\n", n, *by)
		}
		return true, err
	case "paused":
		p, err := queue.Paused()
		for a, t := range p {
			fmt.Printf("%s since %s\n", a, t.Local().Format("Mon Jan 02 15:04"))
		}
		if len(p) == 0 {
			fmt.Println("nothing paused")
		}
		return true, err
	}
	return false, nil
}
