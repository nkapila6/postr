package main

// Account-level numbers for the Home dashboard: subscribers and followers,
// YouTube watch time, and Instagram post insights when the logins allow it.

import (
	"context"
	"errors"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nkapila6/postr/internal/cache"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/youtube"
)

type acctStats struct {
	YT     map[string]youtube.ChannelStats
	Days   map[string][]youtube.Day // YouTube Analytics, last 28 days
	IGProf map[string]instagram.Profile
	Ins    map[string]instagram.Insights // by media id
	// views by traffic source and by country, every YouTube account added up
	Traffic, Countries map[string]int64
	Subs               map[string]int64  // subscribers gained, by YouTube video id
	Titles             map[string]string // titles of videos older than the post lists
	// notes say what's missing and how to get it, at most one per kind
	NoWatch, NoInsights bool
	Loaded              bool
}

type acctStatsMsg acctStats

func (m *app) loadAcctStats(force bool) tea.Cmd {
	ctx := m.ctx
	media := map[string][]instagram.Media{}
	for k, v := range m.igMedia {
		media[k] = v
	}
	known := map[string]bool{}
	for _, vids := range m.ytVids {
		for _, v := range vids {
			known[v.ID] = true
		}
	}
	return func() tea.Msg {
		var hit acctStats
		if !force && cache.Get("account-stats", cache.StatsTTL, &hit) {
			return acctStatsMsg(hit)
		}
		ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		out := acctStats{YT: map[string]youtube.ChannelStats{}, Days: map[string][]youtube.Day{},
			Traffic: map[string]int64{}, Countries: map[string]int64{}, Subs: map[string]int64{}, Titles: map[string]string{},
			IGProf: map[string]instagram.Profile{}, Ins: map[string]instagram.Insights{}, Loaded: true}
		var mu sync.Mutex
		var wg sync.WaitGroup
		var rows []statRow
		now := time.Now()
		for _, a := range allAccounts() {
			wg.Add(1)
			go func() {
				defer wg.Done()
				switch a.platform {
				case "youtube":
					c, err := youtube.Open(a.name)
					if err != nil {
						return
					}
					st, err := c.ChannelStats(ctx)
					days, derr := c.Analytics(ctx, 28)
					var src, geo []youtube.Share
					var subs map[string]int64
					if derr == nil {
						src, _ = c.TrafficSources(ctx, 28)
						geo, _ = c.Countries(ctx, 28)
						subs, _ = c.SubsByVideo(ctx)
					}
					// titles for videos older than the post list
					var missing []string
					for id := range subs {
						if !known[id] {
							missing = append(missing, id)
						}
					}
					var old []youtube.Video
					for i := 0; i < len(missing); i += 50 {
						vs, _ := c.Videos(ctx, missing[i:min(i+50, len(missing))])
						old = append(old, vs...)
					}
					mu.Lock()
					for id, n := range subs {
						out.Subs[id] = n
					}
					for _, v := range old {
						out.Titles[v.ID] = v.Title
					}
					for _, s := range src {
						out.Traffic[s.Key] += s.Views
					}
					for _, s := range geo {
						out.Countries[s.Key] += s.Views
					}
					defer mu.Unlock()
					if err == nil {
						out.YT[a.name] = st
						rows = append(rows, statRow{At: now, Platform: "followers", Account: a.name, ID: "youtube:" + a.name, Views: st.Views, Likes: st.Subscribers})
					}
					if errors.Is(derr, youtube.ErrNoAnalytics) {
						out.NoWatch = true
					} else if derr == nil {
						out.Days[a.name] = days
					}
				case "instagram":
					c, err := instagram.Open(a.name)
					if err != nil {
						return
					}
					p, err := c.Profile(ctx)
					ins := map[string]instagram.Insights{}
					denied := false
					for _, x := range media[a.name][:min(12, len(media[a.name]))] {
						in, ierr := c.Insights(ctx, x.ID)
						if errors.Is(ierr, instagram.ErrNoInsights) {
							denied = true
							break
						}
						if ierr == nil {
							ins[x.ID] = in
						}
					}
					mu.Lock()
					defer mu.Unlock()
					if err == nil {
						out.IGProf[a.name] = p
						rows = append(rows, statRow{At: now, Platform: "followers", Account: a.name, ID: "instagram:" + a.name, Likes: p.Followers})
					}
					out.NoInsights = out.NoInsights || denied
					for k, v := range ins {
						out.Ins[k] = v
					}
				}
			}()
		}
		wg.Wait()
		recordStats(rows)
		cache.Set("account-stats", out)
		return acctStatsMsg(out)
	}
}

// followerChange is how many followers an account gained over the last week,
// from the snapshots; ok is false until there's a week-old snapshot.
func followerChange(key string, now int64) (int64, bool) {
	rows := statSeries("followers", key)
	cut := time.Now().AddDate(0, 0, -7)
	var base *statRow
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

func (m *app) anyLoading() bool {
	for _, v := range m.loading {
		if v {
			return true
		}
	}
	return false
}
