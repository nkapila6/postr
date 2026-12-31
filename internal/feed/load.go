package feed

// The network side of the dashboards: post lists and account numbers, cached
// on disk so opening postr a few times in a row doesn't refetch everything.

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/accounts"
	"github.com/nkapila6/postr/internal/cache"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/youtube"
)

// IGPosts is an Instagram account's recent media and its publishing quota.
type IGPosts struct {
	Media       []instagram.Media
	Used, Total int
}

// YouTubePosts is a channel's last 50 uploads. force skips the cache.
func YouTubePosts(ctx context.Context, c *youtube.Client, account string, force bool) ([]youtube.Video, error) {
	var vids []youtube.Video
	if !force && cache.Get("yt-list-"+account, cache.ListTTL, &vids) {
		return vids, nil
	}
	vids, err := c.List(ctx, 50)
	if err == nil {
		cache.Set("yt-list-"+account, vids)
	}
	return vids, err
}

// InstagramPosts is an account's last 25 posts. force skips the cache.
func InstagramPosts(ctx context.Context, account string, force bool) (IGPosts, error) {
	var hit IGPosts
	if !force && cache.Get("ig-list-"+account, cache.ListTTL, &hit) {
		return hit, nil
	}
	c, err := instagram.Open(account)
	if err != nil {
		return IGPosts{}, err
	}
	media, err := c.List(ctx, 25)
	if err != nil {
		return IGPosts{}, err
	}
	used, total, _ := c.Quota(ctx)
	hit = IGPosts{media, used, total}
	cache.Set("ig-list-"+account, hit)
	return hit, nil
}

// Account-level numbers for the Home dashboard: subscribers and followers,
// YouTube watch time, and Instagram post insights when the logins allow it.
type AccountStats struct {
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

// Stats loads AccountStats for every account. media is the Instagram posts
// already loaded (their insights are fetched); knownYT is video ids already
// loaded, so only older videos' titles are looked up. force skips the cache.
func Stats(ctx context.Context, force bool, media map[string][]instagram.Media, knownYT map[string]bool) AccountStats {
	var hit AccountStats
	if !force && cache.Get("account-stats", cache.StatsTTL, &hit) {
		return hit
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	out := AccountStats{YT: map[string]youtube.ChannelStats{}, Days: map[string][]youtube.Day{},
		Traffic: map[string]int64{}, Countries: map[string]int64{}, Subs: map[string]int64{}, Titles: map[string]string{},
		IGProf: map[string]instagram.Profile{}, Ins: map[string]instagram.Insights{}, Loaded: true}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var rows []Row
	now := time.Now()
	for _, a := range accounts.List() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch a.Platform {
			case "youtube":
				c, err := youtube.Open(a.Name)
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
					if !knownYT[id] {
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
					out.YT[a.Name] = st
					rows = append(rows, Row{At: now, Platform: "followers", Account: a.Name, ID: "youtube:" + a.Name, Views: st.Views, Likes: st.Subscribers})
				}
				if errors.Is(derr, youtube.ErrNoAnalytics) {
					out.NoWatch = true
				} else if derr == nil {
					out.Days[a.Name] = days
				}
			case "instagram":
				c, err := instagram.Open(a.Name)
				if err != nil {
					return
				}
				p, err := c.Profile(ctx)
				ins := map[string]instagram.Insights{}
				denied := false
				for _, x := range media[a.Name][:min(12, len(media[a.Name]))] {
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
					out.IGProf[a.Name] = p
					rows = append(rows, Row{At: now, Platform: "followers", Account: a.Name, ID: "instagram:" + a.Name, Likes: p.Followers})
				}
				out.NoInsights = out.NoInsights || denied
				for k, v := range ins {
					out.Ins[k] = v
				}
			}
		}()
	}
	wg.Wait()
	Record(rows)
	cache.Set("account-stats", out)
	return out
}
