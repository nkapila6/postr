package main

// Platforms only give today's numbers, so postr writes them down now and
// then (stats.jsonl) to draw how a post grew. The app records whatever it
// loads, and the scheduler takes a snapshot each morning.

import (
	"context"
	"fmt"
	"time"

	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

// snapshotAll fetches every account's recent posts, records their numbers,
// and returns everything it fetched (recorded or not).
func snapshotAll(ctx context.Context) []feed.Row {
	var all []feed.Row
	for _, a := range allAccounts() {
		switch a.platform {
		case "youtube":
			if c, err := youtube.Open(a.name); err == nil {
				if vs, err := c.List(ctx, 50); err == nil {
					rows := feed.YouTubeRows(a.name, vs)
					feed.Record(rows)
					all = append(all, rows...)
				}
			}
		case "instagram":
			if c, err := instagram.Open(a.name); err == nil {
				if ms, err := c.List(ctx, 50); err == nil {
					rows := feed.InstagramRows(a.name, ms)
					feed.Record(rows)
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
func weekSummary(fresh []feed.Row) (title, body string) {
	rows := append(feed.All(), fresh...)
	since := time.Now().AddDate(0, 0, -7)
	type span struct {
		first, last feed.Row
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
			base = feed.Row{} // posted this week: count all of it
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
