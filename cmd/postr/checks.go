package main

// Softer checks than post.Validate: things that won't fail a post but make
// it worse, and the same clip landing days apart on different platforms.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/folder"
	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
)

var (
	hashtagRe  = regexp.MustCompile(`(?:^|\s)#[\p{L}\p{N}_]+`)
	leftoverRe = regexp.MustCompile(`\{\{|\}\}|\*\*[A-Z][a-z ]+:?\*\*|\bTODO\b|\bTBD\b|\bXXX\b`)
)

// captionChecks looks at the words of a post the way a viewer will see them.
func captionChecks(s *post.Spec) []check {
	var out []check
	if y := s.YouTube; y != nil {
		if n := len([]rune(y.Title)); n > 70 {
			out = append(out, warn("YouTube title is long; feeds cut it around 70 characters (%d)", n))
		}
		desc := or(y.Description, s.Text)
		if desc == "" {
			out = append(out, warn("YouTube description is empty"))
		}
		if n := len(desc); n > 5000 {
			out = append(out, bad("YouTube description is %d bytes, max 5000", n))
		}
		tags := 0
		for _, t := range y.Tags {
			tags += len(t) + 1
		}
		if tags > 500 {
			out = append(out, bad("YouTube tags add up to %d characters, max 500", tags))
		}
		out = append(out, leftovers("YouTube", y.Title+"\n"+desc)...)
	}
	if g := s.Instagram; g != nil {
		c := or(g.Caption, s.Text)
		if strings.TrimSpace(c) == "" {
			out = append(out, warn("Instagram caption is empty"))
		}
		first, _, _ := strings.Cut(c, "\n")
		if n := len([]rune(first)); n > 125 {
			out = append(out, warn("first line is long; Instagram shows about 125 characters before \"more\" (%d)", n))
		}
		if n := len(hashtagRe.FindAllString(c, -1)); n > 5 {
			out = append(out, warn("over 5 hashtags; Instagram allows 5 since Dec 2025, so the rest may be dropped (%d)", n))
		}
		out = append(out, leftovers("Instagram", c)...)
	}
	if l := s.LinkedIn; l != nil {
		t := or(l.Text, s.Text)
		if n := len([]rune(t)); n > 210 {
			first := []rune(t)[:210]
			out = append(out, ok("LinkedIn shows the first ~210 characters before \"see more\": %q", oneLine(string(first), 60)+"..."))
		}
		out = append(out, leftovers("LinkedIn", t)...)
	}
	return out
}

func leftovers(where, text string) []check {
	if m := leftoverRe.FindString(text); m != "" {
		return []check{warn("%s text still has %q in it; a placeholder or markdown left over?", where, m)}
	}
	return nil
}

// crossGap is how far apart the same clip may go out on two platforms before
// it gets flagged.
const crossGap = 3 * 24 * time.Hour

type twin struct {
	acct string
	at   time.Time
	job  string // queue job id, "" when it came from a folder log
}

// specMedia maps "platform:account" to the file a spec posts there.
func specMedia(s *post.Spec) map[string]string {
	out := map[string]string{}
	if g := s.Instagram; g != nil {
		m := g.Media
		if len(g.Carousel) > 0 {
			m = g.Carousel[0]
		}
		out["instagram:"+g.Account] = or(m, s.Media)
	}
	if l := s.LinkedIn; l != nil && or(l.Media, s.Media) != post.NoMedia {
		out["linkedin:"+or(l.Account, "me")] = or(l.Media, s.Media)
	}
	if y := s.YouTube; y != nil {
		out["youtube:"+y.Account] = or(y.Media, s.Media)
	}
	for k, v := range out {
		if v == "" {
			delete(out, k)
		}
	}
	return out
}

// logAccount turns a folder log name (postr-ig-NAME.json) into "platform:account".
func logAccount(file string) string {
	name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "postr-"), ".json")
	switch {
	case strings.HasPrefix(name, "ig-"):
		return "instagram:" + name[3:]
	case strings.HasPrefix(name, "li-"):
		return "linkedin:" + name[3:]
	}
	return "youtube:" + name
}

// twins finds when a clip goes out on other platforms: the folder logs next
// to the file (that's where YouTube's own schedule lives) and the queue.
func twins(media, self string, jobs []*queue.Job, gone map[string]bool) []twin {
	var out []twin
	seen := map[string]bool{}
	selfPlat, _, _ := strings.Cut(self, ":")
	other := func(acct string) bool {
		p, _, _ := strings.Cut(acct, ":")
		return p != selfPlat
	}
	logs, _ := filepath.Glob(filepath.Join(filepath.Dir(media), "postr-*.json"))
	for _, l := range logs {
		acct := logAccount(l)
		if !other(acct) {
			continue
		}
		dir, key := filepath.Dir(l), strings.TrimPrefix(filepath.Base(l), "postr-")
		for name, p := range folder.ReadLog(dir, strings.TrimSuffix(key, ".json")) {
			if filepath.Base(name) == filepath.Base(media) {
				at := p.PublishAt
				if at.IsZero() {
					at = p.Uploaded
				}
				if gone[strings.Split(acct, ":")[0]+" "+p.ID] {
					continue
				}
				out = append(out, twin{acct: acct, at: at})
				seen[acct] = true
			}
		}
	}
	key := strings.ToLower(filepath.Join(filepath.Base(filepath.Dir(media)), filepath.Base(media)))
	for _, j := range jobs {
		if !queue.Live(j, gone) {
			continue
		}
		for acct, k := range queue.MediaKeys(&j.Spec) {
			if k == key && other(acct) && !seen[acct] {
				out = append(out, twin{acct: acct, at: j.At, job: j.ID})
			}
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].at.Before(out[b].at) })
	return out
}

func spacingChecks(s *post.Spec, at time.Time) []check {
	store, err := queue.Open()
	if err != nil {
		return nil
	}
	jobs, _ := store.List()
	return spacingFor(s, at, jobs, history.Gone())
}

type farTwin struct {
	acct string
	twin twin
	gap  time.Duration
}

// farTwins lists the same clip going out more than crossGap away on another platform.
func farTwins(s *post.Spec, at time.Time, jobs []*queue.Job, gone map[string]bool) []farTwin {
	var out []farTwin
	for acct, media := range specMedia(s) {
		if _, err := os.Stat(media); err != nil {
			continue
		}
		for _, t := range twins(media, acct, jobs, gone) {
			gap := t.at.Sub(at)
			if gap < 0 {
				gap = -gap
			}
			if gap > crossGap {
				out = append(out, farTwin{acct, t, gap})
			}
		}
	}
	return out
}

func spacingFor(s *post.Spec, at time.Time, jobs []*queue.Job, gone map[string]bool) []check {
	var out []check
	for _, f := range farTwins(s, at, jobs, gone) {
		out = append(out, warn("%s: the same clip is on %s %s, %s apart", accountLabel(f.acct), accountLabel(f.twin.acct),
			f.twin.at.Local().Format("Mon Jan 02"), days(f.gap)))
	}
	return out
}

func accountLabel(acct string) string {
	p, a, _ := strings.Cut(acct, ":")
	return platformName(p) + " " + a
}

func days(d time.Duration) string {
	n := int(d.Round(24*time.Hour) / (24 * time.Hour))
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

// slotNotes runs the caption and spacing checks over a folder plan. Only
// problems come back; a clean plan says nothing.
func slotNotes(slots []slot) []check {
	store, err := queue.Open()
	if err != nil {
		return nil
	}
	jobs, _ := store.List()
	gone := history.Gone()
	var out []check
	seen := map[string]bool{}
	for _, s := range slots {
		name := filepath.Base(s.Item.File)
		for _, d := range s.Dests {
			spec := slotSpec(d, s)
			for _, c := range append(captionChecks(spec), spacingFor(spec, s.At, jobs, gone)...) {
				if c.lv == lvOK {
					continue
				}
				c.text = name + ": " + c.text
				if !seen[c.text] {
					seen[c.text] = true
					out = append(out, c)
				}
			}
		}
	}
	return out
}

// alignPlan finds, for each waiting job, when its clip goes out on account
// `to`, and returns the job moved to that day at its own time of day.
// Jobs with no twin there are left out.
func alignPlan(jobs []*queue.Job, pick []*queue.Job, to string) map[string]time.Time {
	gone := history.Gone()
	out := map[string]time.Time{}
	for _, j := range pick {
		if j.Status != queue.Pending {
			continue
		}
		for acct, media := range specMedia(&j.Spec) {
			if acct == to {
				continue
			}
			for _, t := range twins(media, acct, jobs, gone) {
				if t.acct != to {
					continue
				}
				d, c := t.at.Local(), j.At.Local()
				at := time.Date(d.Year(), d.Month(), d.Day(), c.Hour(), c.Minute(), 0, 0, time.Local)
				if !at.Equal(j.At) && at.After(time.Now()) {
					out[j.ID] = at
				}
			}
		}
	}
	return out
}

func applyAlign(store *queue.Store, plan map[string]time.Time) error {
	return store.Update(func(jobs []*queue.Job) ([]*queue.Job, error) {
		for _, j := range jobs {
			if at, ok := plan[j.ID]; ok && j.Status == queue.Pending {
				j.At, j.NextTry, j.Updated = at, time.Time{}, time.Now()
			}
		}
		return jobs, nil
	})
}

// sameDay lists days where an account would post more often than its
// busiest day does now.
func sameDay(jobs []*queue.Job, plan map[string]time.Time, acct string) []string {
	before, after := map[string]int{}, map[string]int{}
	for _, j := range jobs {
		if j.Status != queue.Pending || !slices.Contains(j.Accounts(), acct) {
			continue
		}
		at := j.At
		if p, ok := plan[j.ID]; ok {
			at = p
		}
		before[j.At.Local().Format("2006-01-02")]++
		after[at.Local().Format("2006-01-02")]++
	}
	most := 0
	for _, n := range before {
		most = max(most, n)
	}
	var out []string
	for d, n := range after {
		if n > most {
			t, _ := time.ParseInLocation("2006-01-02", d, time.Local)
			out = append(out, fmt.Sprintf("%s (%d)", t.Format("Mon Jan 02"), n))
		}
	}
	sort.Strings(out)
	return out
}
