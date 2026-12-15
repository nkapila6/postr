package queue

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/post"
)

// Accounts names the accounts a job posts as, like "instagram:podcast".
func (j *Job) Accounts() []string { return SpecAccounts(&j.Spec) }

func SpecAccounts(s *post.Spec) []string {
	var out []string
	if s.Has("youtube") && s.YouTube != nil {
		out = append(out, "youtube:"+s.YouTube.Account)
	}
	if s.Has("instagram") && s.Instagram != nil {
		out = append(out, "instagram:"+s.Instagram.Account)
	}
	if s.Has("linkedin") && s.LinkedIn != nil {
		out = append(out, "linkedin:"+or(s.LinkedIn.Account, "me"))
	}
	return out
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// --- paused accounts ---

// Paused accounts keep their queue but nothing goes out until they're
// resumed. Kept in paused.json as account -> when it was paused.
func Paused() (map[string]time.Time, error) {
	p, err := config.Path("paused.json")
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(data, &out)
}

// SetPaused pauses or resumes an account. Resuming returns when it was paused.
func SetPaused(account string, on bool) (time.Time, error) {
	m, err := Paused()
	if err != nil {
		return time.Time{}, err
	}
	since := m[account]
	if on {
		m[account] = time.Now()
	} else {
		delete(m, account)
	}
	p, err := config.Path("paused.json")
	if err != nil {
		return since, err
	}
	data, _ := json.MarshalIndent(m, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return since, err
	}
	return since, os.Rename(tmp, p)
}

// Held reports whether any of the job's accounts is paused.
func (j *Job) Held(paused map[string]time.Time) bool {
	for _, a := range j.Accounts() {
		if _, ok := paused[a]; ok {
			return true
		}
	}
	return false
}

// --- duplicates ---

func mediaKeys(s *post.Spec) map[string]string {
	out := map[string]string{}
	add := func(acct, m string) {
		if m != "" && m != post.NoMedia {
			// folder and name: "01.jpg" alone is far too common to mean the same post
			out[acct] = strings.ToLower(filepath.Join(filepath.Base(filepath.Dir(m)), filepath.Base(m)))
		}
	}
	if s.Instagram != nil {
		m := s.Instagram.Media
		if len(s.Instagram.Carousel) > 0 {
			m = s.Instagram.Carousel[0]
		}
		add("instagram:"+s.Instagram.Account, or(m, s.Media))
	}
	if s.LinkedIn != nil {
		add("linkedin:"+or(s.LinkedIn.Account, "me"), or(s.LinkedIn.Media, s.Media))
	}
	if s.YouTube != nil {
		add("youtube:"+s.YouTube.Account, or(s.YouTube.Media, s.Media))
	}
	return out
}

func textKey(s string) string {
	s = strings.Join(strings.Fields(strings.ToLower(s)), " ")
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// SameText compares post text the way the duplicate checks do: case and
// spacing don't count, and only the first 120 characters.
func SameText(a, b string) bool {
	ka := textKey(a)
	return ka != "" && ka == textKey(b)
}

func specTexts(s *post.Spec) map[string]string {
	out := map[string]string{}
	if s.Instagram != nil {
		out["instagram:"+s.Instagram.Account] = textKey(or(s.Instagram.Caption, s.Text))
	}
	if s.LinkedIn != nil {
		out["linkedin:"+or(s.LinkedIn.Account, "me")] = textKey(or(s.LinkedIn.Text, s.Text))
	}
	if s.YouTube != nil {
		out["youtube:"+s.YouTube.Account] = textKey(s.YouTube.Title)
	}
	return out
}

// Hit is one possible duplicate. Platform and PostID name the live post it
// points at, when there is one, so callers can check it's still up.
type Hit struct {
	Text, Platform, Account, PostID string
	Posted                          bool // already went out, not just queued
}

// Dupes looks for the same file or text already queued, or already posted,
// to the same account. skip is a job id to ignore (the job being edited).
func Dupes(jobs []*Job, s *post.Spec, skip string) []string {
	var out []string
	for _, h := range Hits(jobs, s, skip) {
		out = append(out, h.Text)
	}
	return dedupe(out)
}

func Hits(jobs []*Job, s *post.Spec, skip string) []Hit {
	var out []Hit
	flagged := map[string]bool{}
	media, texts := mediaKeys(s), specTexts(s)
	gone := history.Gone()
	for _, j := range jobs {
		if j.ID == skip || deleted(j, gone) {
			continue
		}
		jm, jt := mediaKeys(&j.Spec), specTexts(&j.Spec)
		for acct, m := range media {
			hit := ""
			switch {
			case jm[acct] == m:
				hit = m
			case texts[acct] != "" && jt[acct] == texts[acct]:
				hit = "the same text"
			}
			if hit == "" {
				continue
			}
			platform, account, _ := strings.Cut(acct, ":")
			h := Hit{Platform: platform, Account: account}
			state := "already queued for " + j.At.Local().Format("Mon Jan 02 15:04")
			if j.Status == Done {
				state = "already posted " + j.At.Local().Format("Mon Jan 02")
				h.PostID, h.Posted = j.Results[platform].ID, true
			}
			flagged[acct] = true
			h.Text = fmt.Sprintf("%s: %s %s (job %s)", acct, hit, state, j.ID)
			out = append(out, h)
		}
	}
	// posts made outside the queue only leave text behind
	if hist, err := history.List(""); err == nil {
		for _, e := range hist {
			if e.Account == "default" {
				e.Account = "me"
			}
			acct := e.Platform + ":" + e.Account
			if t := texts[acct]; t != "" && !flagged[acct] && textKey(e.Text) == t {
				out = append(out, Hit{Platform: e.Platform, Account: e.Account, PostID: e.ID, Posted: true,
					Text: fmt.Sprintf("%s: the same text was already posted %s", acct, e.At.Local().Format("Mon Jan 02"))})
			}
		}
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// deleted: a sent job whose posts were all deleted since doesn't count.
func deleted(j *Job, gone map[string]bool) bool {
	if j.Status != Done || len(j.Results) == 0 {
		return false
	}
	for platform, r := range j.Results {
		if r.ID == "" || !gone[platform+" "+r.ID] {
			return false
		}
	}
	return true
}

// MediaKeys maps "platform:account" to the clip a spec posts there, as
// parent folder plus file name.
func MediaKeys(s *post.Spec) map[string]string { return mediaKeys(s) }

// Live reports whether a job still counts: pending, or sent and not deleted since.
func Live(j *Job, gone map[string]bool) bool {
	return j.Status == Pending || (j.Status == Done && !deleted(j, gone))
}
