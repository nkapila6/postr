package main

// Best times: put scheduled posts at the hours an account's past posts did
// best, the same numbers the Best times view (B) shows.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/cache"
	"github.com/nkapila6/postr/internal/feed"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/youtube"
)

// hourPoints groups views (YouTube) or likes (Instagram) by the local hour
// and weekday a post went out. Posts under 2 days old are left out: they're
// still growing.
type hourPoints struct {
	byHour map[int][]int
	grid   [7][24][]int
}

func (h *hourPoints) add(t time.Time, v int) {
	if time.Since(t) <= 48*time.Hour {
		return
	}
	t = t.Local()
	if h.byHour == nil {
		h.byHour = map[int][]int{}
	}
	h.byHour[t.Hour()] = append(h.byHour[t.Hour()], v)
	wd := (int(t.Weekday()) + 6) % 7
	h.grid[wd][t.Hour()] = append(h.grid[wd][t.Hour()], v)
}

func ytHourPoints(vids []youtube.Video) hourPoints {
	var h hourPoints
	for _, v := range vids {
		if t, err := time.Parse(time.RFC3339, v.Published); err == nil && !v.Scheduled() {
			h.add(t, int(v.Views))
		}
	}
	return h
}

func igHourPoints(media []instagram.Media) hourPoints {
	var h hourPoints
	for _, x := range media {
		if t, err := time.Parse("2006-01-02T15:04:05-0700", x.Timestamp); err == nil {
			h.add(t, int(x.Likes))
		}
	}
	return h
}

// accountHours ranks an account's posting hours, best first. It reads the
// app's cached post list (any age: posting hours don't move fast) and, when
// fetch is set, asks the platform if there's nothing cached.
func accountHours(ctx context.Context, d dest, fetch bool) []int {
	var h hourPoints
	const anyAge = 30 * 24 * time.Hour
	switch d.Platform {
	case "youtube":
		var vids []youtube.Video
		if !cache.Get("yt-list-"+d.Account, anyAge, &vids) && fetch {
			if c, err := youtube.Open(d.Account); err == nil {
				vids, _ = c.List(ctx, 50)
			}
		}
		h = ytHourPoints(vids)
	case "instagram":
		var hit feed.IGPosts
		if !cache.Get("ig-list-"+d.Account, anyAge, &hit) && fetch {
			if c, err := instagram.Open(d.Account); err == nil {
				hit.Media, _ = c.List(ctx, 25)
			}
		}
		h = igHourPoints(hit.Media)
	}
	var out []int
	for _, s := range bestHours(h.byHour) {
		out = append(out, s.hour)
	}
	return out
}

// bestFor picks whose history to follow for a folder going to several
// accounts: YouTube first (views say more than likes), then the order given.
func bestFor(ctx context.Context, dests []dest, fetch bool) (dest, []int) {
	order := slices.Clone(dests)
	slices.SortStableFunc(order, func(a, b dest) int {
		return boolInt(b.Platform == "youtube") - boolInt(a.Platform == "youtube")
	})
	for _, d := range order {
		if hs := accountHours(ctx, d, fetch); len(hs) > 0 {
			return d, hs
		}
	}
	return dest{}, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// bestSlots places n posts every gap from day's date on, at the best hours.
// Once a day or less often, every post goes at the best hour; k posts a day
// use the top k hours, in clock order. Short of k good hours, the rest are
// spaced gap apart from the best one. A slot already past moves a day on.
func bestSlots(day time.Time, gap time.Duration, n int, hours []int, now time.Time) []time.Time {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	at := func(d time.Time, h int) time.Time {
		return time.Date(d.Year(), d.Month(), d.Day(), h, 0, 0, 0, d.Location())
	}
	out := make([]time.Time, n)
	if gap >= 24*time.Hour {
		for i := range out {
			out[i] = at(day.Add(time.Duration(i)*gap), hours[0])
		}
	} else {
		k := max(1, int((24*time.Hour+gap/2)/gap))
		hs := slices.Clone(hours[:min(k, len(hours))])
		for h := hours[0]; len(hs) < k; {
			h = (h + int(gap/time.Hour)) % 24
			if !slices.Contains(hs, h) {
				hs = append(hs, h)
			}
		}
		slices.Sort(hs)
		for i := range out {
			out[i] = at(day.AddDate(0, 0, i/k), hs[i%k])
		}
	}
	// keep the spacing: if the first is past, everything moves a day
	for len(out) > 0 && out[0].Before(now) {
		for i := range out {
			out[i] = out[i].AddDate(0, 0, 1)
		}
	}
	return out
}

func hoursLabel(hs []int, k int) string {
	var parts []string
	for _, h := range hs[:min(k, len(hs))] {
		parts = append(parts, fmt.Sprintf("%02d:00", h))
	}
	return strings.Join(parts, ", ")
}

// isBest says whether a start value asks for best times.
func isBest(s string) bool {
	return strings.EqualFold(strings.TrimSpace(s), "best")
}
