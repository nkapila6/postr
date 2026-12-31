package feed

// Platforms only give today's numbers, so postr writes them down now and
// then (stats.jsonl) to draw how a post grew.

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/youtube"
)

type Row struct {
	At       time.Time `json:"at"`
	Platform string    `json:"platform"`
	Account  string    `json:"account"`
	ID       string    `json:"id"`
	Title    string    `json:"title,omitempty"`
	Posted   time.Time `json:"posted,omitzero"`
	Views    int64     `json:"views,omitempty"`
	Likes    int64     `json:"likes,omitempty"`
	Comments int64     `json:"comments,omitempty"`
}

// gap keeps the file small: one row per post every few hours is plenty.
const gap = 6 * time.Hour

var (
	statMu   sync.Mutex
	statLast map[string]time.Time // platform+id -> newest row
	statAll  []Row
)

func load() {
	if statLast != nil {
		return
	}
	statLast = map[string]time.Time{}
	p, err := config.Path("stats.jsonl")
	if err != nil {
		return
	}
	f, err := os.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r Row
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			statAll = append(statAll, r)
			if k := r.Platform + " " + r.ID; r.At.After(statLast[k]) {
				statLast[k] = r.At
			}
		}
	}
}

func Record(rows []Row) {
	statMu.Lock()
	defer statMu.Unlock()
	load()
	var fresh []Row
	for _, r := range rows {
		if k := r.Platform + " " + r.ID; r.At.Sub(statLast[k]) >= gap {
			statLast[k] = r.At
			fresh = append(fresh, r)
		}
	}
	if len(fresh) == 0 {
		return
	}
	p, err := config.Path("stats.jsonl")
	if err != nil {
		return
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, r := range fresh {
		enc.Encode(r)
	}
	statAll = append(statAll, fresh...)
}

func YouTubeRows(acc string, vids []youtube.Video) []Row {
	now := time.Now()
	var out []Row
	for _, v := range vids {
		if !v.Scheduled() {
			posted, _ := time.Parse(time.RFC3339, v.Published)
			out = append(out, Row{At: now, Platform: "youtube", Account: acc, ID: v.ID, Title: v.Title, Posted: posted,
				Views: v.Views, Likes: v.Likes, Comments: v.Comments})
		}
	}
	return out
}

func InstagramRows(acc string, media []instagram.Media) []Row {
	now := time.Now()
	var out []Row
	for _, x := range media {
		posted, _ := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp)
		first, _, _ := strings.Cut(x.Caption, "\n")
		out = append(out, Row{At: now, Platform: "instagram", Account: acc, ID: x.ID, Title: first, Posted: posted,
			Likes: x.Likes, Comments: x.Comments})
	}
	return out
}

// Series is one post's numbers over time, oldest first.
func Series(platform, id string) []Row {
	statMu.Lock()
	defer statMu.Unlock()
	load()
	var out []Row
	for _, r := range statAll {
		if r.Platform == platform && r.ID == id {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].At.Before(out[b].At) })
	return out
}

// FollowerChange is how many followers an account gained over the last week,
// from the snapshots; ok is false until there's a week-old snapshot.
func FollowerChange(key string, now int64) (int64, bool) {
	rows := Series("followers", key)
	cut := time.Now().AddDate(0, 0, -7)
	var base *Row
	for i := range rows {
		if rows[i].At.Before(cut) {
			base = &rows[i]
		}
	}
	if base == nil {
		if len(rows) > 0 && time.Since(rows[0].At) > 24*time.Hour {
			return now - rows[0].Likes, true
		}
		return 0, false
	}
	return now - base.Likes, true
}

// All is every snapshot row recorded so far, in file order.
func All() []Row {
	statMu.Lock()
	defer statMu.Unlock()
	load()
	return append([]Row(nil), statAll...)
}
