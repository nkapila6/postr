// Package history keeps a local record of every post postr publishes.
// LinkedIn won't let us read a member's own posts back (r_member_social is a
// closed permission), so this is the only way to list and delete them later.
package history

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"time"

	"github.com/nkapila6/postr/internal/config"
)

type Entry struct {
	At       time.Time `json:"at"`
	Platform string    `json:"platform"`
	Job      string    `json:"job,omitempty"` // queue job that made it
	Account  string    `json:"account,omitempty"`
	ID       string    `json:"id"`
	URL      string    `json:"url,omitempty"`
	Text     string    `json:"text,omitempty"`
	Deleted  bool      `json:"deleted,omitempty"`
}

func path() (string, error) { return config.Path("history.jsonl") }

// Add appends one entry. Append-only so a crash can't lose earlier lines.
func Add(e Entry) error {
	p, err := path()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	_, err = f.Write(append(b, '\n'))
	return err
}

// MarkDeleted records that a post was removed; List then leaves it out.
func MarkDeleted(platform, id string) error {
	return Add(Entry{At: time.Now(), Platform: platform, ID: id, Deleted: true})
}

// List returns live posts, newest first. platform "" means all.
func List(platform string) ([]Entry, error) {
	p, err := path()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var all []Entry
	gone := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Deleted {
			gone[e.Platform+" "+e.ID] = true
			continue
		}
		all = append(all, e)
	}
	var out []Entry
	for _, e := range all {
		if !gone[e.Platform+" "+e.ID] && (platform == "" || e.Platform == platform) {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].At.After(out[b].At) })
	return out, sc.Err()
}

// Gone returns "platform id" keys of posts marked deleted.
func Gone() map[string]bool {
	out := map[string]bool{}
	p, err := path()
	if err != nil {
		return out
	}
	f, err := os.Open(p)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Deleted {
			out[e.Platform+" "+e.ID] = true
		}
	}
	return out
}

// Posted finds what a queue job already published on a platform. Deleted posts
// still count: the job did go out, so it must not go out again.
func Posted(job, platform string) (Entry, bool) {
	if job == "" {
		return Entry{}, false
	}
	p, err := path()
	if err != nil {
		return Entry{}, false
	}
	f, err := os.Open(p)
	if err != nil {
		return Entry{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Job == job && e.Platform == platform && !e.Deleted {
			return e, true
		}
	}
	return Entry{}, false
}
