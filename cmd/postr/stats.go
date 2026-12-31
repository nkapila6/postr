package main

// Platforms only give today's numbers, so postr writes them down now and
// then (stats.jsonl) to draw how a post grew. The app records whatever it
// loads, and the scheduler takes a snapshot each morning.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

type statRow struct {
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

// statGap keeps the file small: one row per post every few hours is plenty.
const statGap = 6 * time.Hour

var (
	statMu   sync.Mutex
	statLast map[string]time.Time // platform+id -> newest row
	statAll  []statRow
)

func statLoad() {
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
		var r statRow
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			statAll = append(statAll, r)
			if k := r.Platform + " " + r.ID; r.At.After(statLast[k]) {
				statLast[k] = r.At
			}
		}
	}
}

func recordStats(rows []statRow) {
	statMu.Lock()
	defer statMu.Unlock()
	statLoad()
	var fresh []statRow
	for _, r := range rows {
		if k := r.Platform + " " + r.ID; r.At.Sub(statLast[k]) >= statGap {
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

func ytStatRows(acc string, vids []youtube.Video) []statRow {
	now := time.Now()
	var out []statRow
	for _, v := range vids {
		if !v.Scheduled() {
			posted, _ := time.Parse(time.RFC3339, v.Published)
			out = append(out, statRow{At: now, Platform: "youtube", Account: acc, ID: v.ID, Title: v.Title, Posted: posted,
				Views: v.Views, Likes: v.Likes, Comments: v.Comments})
		}
	}
	return out
}

func igStatRows(acc string, media []instagram.Media) []statRow {
	now := time.Now()
	var out []statRow
	for _, x := range media {
		posted, _ := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp)
		first, _, _ := strings.Cut(x.Caption, "\n")
		out = append(out, statRow{At: now, Platform: "instagram", Account: acc, ID: x.ID, Title: first, Posted: posted,
			Likes: x.Likes, Comments: x.Comments})
	}
	return out
}

// statSeries is one post's numbers over time, oldest first.
func statSeries(platform, id string) []statRow {
	statMu.Lock()
	defer statMu.Unlock()
	statLoad()
	var out []statRow
	for _, r := range statAll {
		if r.Platform == platform && r.ID == id {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].At.Before(out[b].At) })
	return out
}

// snapshotAll fetches every account's recent posts, records their numbers,
// and returns everything it fetched (recorded or not).
func snapshotAll(ctx context.Context) []statRow {
	var all []statRow
	for _, a := range allAccounts() {
		switch a.platform {
		case "youtube":
			if c, err := youtube.Open(a.name); err == nil {
				if vs, err := c.List(ctx, 50); err == nil {
					rows := ytStatRows(a.name, vs)
					recordStats(rows)
					all = append(all, rows...)
				}
			}
		case "instagram":
			if c, err := instagram.Open(a.name); err == nil {
				if ms, err := c.List(ctx, 50); err == nil {
					rows := igStatRows(a.name, ms)
					recordStats(rows)
					all = append(all, rows...)
				}
			}
		}
	}
	return all
}

// weekSummary sums up the last 7 days from the snapshots: posts that went
// out, views and likes gained, the post that grew most, and what's queued.
// fresh are rows just fetched; they count as the newest numbers even when
// they were too close to the last snapshot to be written down.
func weekSummary(fresh []statRow) (title, body string) {
	statMu.Lock()
	statLoad()
	rows := append(append([]statRow(nil), statAll...), fresh...)
	statMu.Unlock()
	since := time.Now().AddDate(0, 0, -7)
	type span struct {
		first, last statRow
		seen        bool
	}
	per := map[string]*span{}
	for _, r := range rows {
		k := r.Platform + " " + r.ID
		s := per[k]
		if s == nil {
			s = &span{}
			per[k] = s
		}
		// the baseline is the newest row from before the week started, or the first in it
		if !s.seen || (r.At.Before(since) && r.At.After(s.first.At)) {
			s.first, s.seen = r, true
		}
		if !r.At.Before(s.last.At) {
			s.last = r
		}
	}
	posts, views, likes := 0, int64(0), int64(0)
	best, bestGain := "", int64(0)
	for _, s := range per {
		if s.last.Posted.After(since) {
			posts++
		}
		base := s.first
		if s.last.Posted.After(since) {
			base = statRow{} // posted this week: count all of it
		}
		dv, dl := s.last.Views-base.Views, s.last.Likes-base.Likes
		views += max(0, dv)
		likes += max(0, dl)
		if g := dv + dl; g > bestGain && s.last.Title != "" {
			best, bestGain = s.last.Title, g
		}
	}
	next := 0
	if store, err := queue.Open(); err == nil {
		jobs, _ := store.List()
		for _, j := range jobs {
			if j.Status == queue.Pending && j.At.Before(time.Now().AddDate(0, 0, 7)) {
				next++
			}
		}
	}
	title = "your week"
	body = fmt.Sprintf("%d posts, +%d views, +%d likes.", posts, views, likes)
	if best != "" {
		body += fmt.Sprintf(" Best: %s (+%d).", oneLine(best, 50), bestGain)
	}
	body += fmt.Sprintf(" %d queued for next week.", next)
	if len(rows) == 0 {
		body = "No numbers yet: postr starts recording them today, so next week's summary will have them."
	}
	return title, body
}

func cmdSummary() error {
	_, body := weekSummary(snapshotAll(context.Background()))
	fmt.Println(body)
	return nil
}
