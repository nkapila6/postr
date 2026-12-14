package main

import (
	"context"
	"sync"
	"time"

	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/instagram"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/youtube"
)

// liveDupes is queue.Dupes, but any hit on an already-posted post is
// checked against the platform first: postr's records go stale when a post
// is deleted by hand. Gone posts are marked deleted in history so they
// aren't looked up again. If the lookup fails the warning stays.
func liveDupes(ctx context.Context, jobs []*queue.Job, s *post.Spec, skip string) []string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var out []string
	seen := map[string]bool{}
	for _, h := range queue.Hits(jobs, s, skip) {
		if h.PostID != "" && postGone(ctx, h.Platform, h.Account, h.PostID) {
			continue
		}
		if !seen[h.Text] {
			seen[h.Text] = true
			out = append(out, h.Text)
		}
	}
	return out
}

var (
	goneMu    sync.Mutex
	goneCache = map[string]bool{}
)

func postGone(ctx context.Context, platform, account, id string) bool {
	key := platform + " " + id
	goneMu.Lock()
	g, ok := goneCache[key]
	goneMu.Unlock()
	if ok {
		return g
	}
	live, err := postLive(ctx, platform, account, id)
	if err != nil {
		return false // can't tell, so keep warning
	}
	goneMu.Lock()
	goneCache[key] = !live
	goneMu.Unlock()
	if !live {
		history.MarkDeleted(platform, id)
	}
	return !live
}

func postLive(ctx context.Context, platform, account, id string) (bool, error) {
	switch platform {
	case "instagram":
		c, err := instagram.Open(account)
		if err != nil {
			return true, err
		}
		return c.Exists(ctx, id)
	case "youtube":
		c, err := youtube.Open(account)
		if err != nil {
			return true, err
		}
		vs, err := c.Videos(ctx, []string{id})
		return len(vs) > 0, err
	case "linkedin":
		c, err := liClient("")
		if err != nil {
			return true, err
		}
		return c.Exists(ctx, id)
	}
	return true, nil
}
