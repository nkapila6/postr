package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/service"
	"github.com/nkapila6/postr/internal/tunnel"
)

// doctorChecks looks over the whole setup. online also tries every login
// against its API, which is slower and spends a little quota.
func doctorChecks(ctx context.Context, online bool) []check {
	var out []check
	for _, a := range allAccounts() {
		name := platformName(a.platform) + " " + a.name
		switch {
		case online:
			for _, c := range loginCheck(ctx, a.platform, a.name) {
				if !strings.Contains(c.text, a.name) {
					c.text = name + ": " + c.text
				}
				out = append(out, c)
			}
		case a.state == 2:
			out = append(out, bad("%s: login expired, run postr auth %s --account %s", name, a.platform, a.name))
		case a.state == 1:
			out = append(out, warn("%s: login runs out soon (%s)", name, a.login))
		}
	}

	switch on, known := service.Running(); {
	case on:
		out = append(out, ok("scheduler is running"))
	case known:
		out = append(out, bad("scheduler is off: postr daemon install"))
	}
	// Instagram media goes through these when direct upload isn't available
	for _, name := range strings.Split(settingValue("tunnels"), ",") {
		if err := tunnel.Check(name); err != nil {
			out = append(out, warn("tunnel %s: %v", name, err))
		} else {
			out = append(out, ok("tunnel %s ready", name))
		}
	}
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		out = append(out, ok("ffmpeg found"))
	} else {
		out = append(out, warn("ffmpeg not installed: pictures for queued videos in the app"))
	}

	store, err := queue.Open()
	if err != nil {
		return append(out, bad("queue: %v", err))
	}
	jobs, err := store.List()
	if err != nil {
		return append(out, bad("queue: %v", err))
	}
	paused, _ := queue.Paused()
	for a, since := range paused {
		out = append(out, warn("%s is paused since %s", a, since.Local().Format("Mon Jan 02")))
	}
	waiting, failed, overdue := 0, 0, 0
	for _, j := range jobs {
		switch {
		case j.Status == queue.Failed:
			failed++
		case j.Status == queue.Pending:
			waiting++
			if time.Since(j.At) > 15*time.Minute && !j.Held(paused) {
				overdue++
			}
		}
	}
	out = append(out, ok("%d post(s) waiting in the queue", waiting))
	if failed > 0 {
		out = append(out, bad("%d post(s) failed: postr queue ls, then retry or rm", failed))
	}
	if overdue > 0 {
		out = append(out, bad("%d post(s) are overdue by 15+ minutes; is the scheduler running and online?", overdue))
	}
	gone := history.Gone()
	apart, captions := map[string]int{}, map[string]int{}
	for _, j := range jobs {
		if j.Status != queue.Pending {
			continue
		}
		for _, f := range farTwins(&j.Spec, j.At, jobs, gone) {
			apart[accountLabel(f.acct)+" and "+accountLabel(f.twin.acct)]++
		}
		for _, c := range captionChecks(&j.Spec) {
			if c.lv == lvBad {
				out = append(out, bad("job %s: %s", j.ID[:8], c.text))
			} else if c.lv == lvWarn {
				captions[countRe.ReplaceAllString(c.text, "")]++
			}
		}
	}
	for pair, n := range apart {
		out = append(out, warn("%d queued post(s) are 3+ days apart from the same clip between %s: postr queue align", n, pair))
	}
	for text, n := range captions {
		out = append(out, warn("%d queued post(s): %s", n, text))
	}
	seen := map[string]bool{}
	for _, j := range jobs {
		if j.Status != queue.Pending {
			continue
		}
		for _, d := range liveDupes(ctx, jobs, &j.Spec, j.ID) {
			if !seen[d] {
				seen[d] = true
				out = append(out, warn("duplicate? job %s and %s", j.ID, d))
			}
		}
	}
	return out
}

var countRe = regexp.MustCompile(` \(\d+\)$`)

func cmdDoctor(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	problems := 0
	for _, c := range doctorChecks(ctx, true) {
		mark := "ok  "
		switch c.lv {
		case lvWarn:
			mark = "note"
		case lvBad:
			mark = "FAIL"
			problems++
		}
		fmt.Printf("%s  %s\n", mark, c.text)
	}
	if problems > 0 {
		fmt.Fprintf(os.Stderr, "\n%d problem(s)\n", problems)
		os.Exit(1)
	}
	return nil
}

// morningCheck runs from the scheduler once a day after 9am and sends a
// notification only when something needs attention. It stays offline so it
// can't spend quota or trip rate limits.
func morningCheck(ctx context.Context, notify func(title, msg string)) {
	last, lastWeek := "", ""
	for {
		now := time.Now()
		// Sunday evening: how the week went
		if _, wk := now.ISOWeek(); now.Weekday() == time.Sunday && now.Hour() >= 18 && fmt.Sprint(wk) != lastWeek {
			lastWeek = fmt.Sprint(wk)
			notify(weekSummary(snapshotAll(ctx)))
		}
		if day := now.Format("2006-01-02"); now.Hour() >= 9 && day != last {
			last = day
			snapshotAll(ctx)
			var lines []string
			for _, c := range doctorChecks(ctx, false) {
				if c.lv == lvBad || (c.lv == lvWarn && strings.Contains(c.text, "duplicate")) {
					lines = append(lines, c.text)
				}
			}
			if len(lines) > 0 {
				msg := lines[0]
				if len(lines) > 1 {
					msg = fmt.Sprintf("%s (and %d more, run postr doctor)", lines[0], len(lines)-1)
				}
				notify("needs a look", msg)
			}
		}
		select {
		case <-time.After(15 * time.Minute):
		case <-ctx.Done():
			return
		}
	}
}
