package main

import (
	"context"
	"fmt"
	"log"
	"strings"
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

// dupeGuard is the scheduler's last look before a post goes out. It holds a
// job when the same media or text already went out to that account, by
// postr's records or by the account's own recent posts. Only posts count, not
// other queued jobs: two identical queued jobs would otherwise hold each other.
// The account lookup also catches posts made by hand or lost by a crash.
// If a lookup fails the post goes ahead, as it did before this check existed.
func dupeGuard(ctx context.Context, j *queue.Job, jobs []*queue.Job) string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	left := map[string]bool{}
	for _, t := range j.Remaining() {
		left[t] = true
	}
	for _, h := range queue.Hits(jobs, &j.Spec, j.ID) {
		if !h.Posted || !left[h.Platform] {
			continue
		}
		if h.PostID != "" && postGone(ctx, h.Platform, h.Account, h.PostID) {
			continue
		}
		return h.Text
	}
	if ig := j.Spec.Instagram; left["instagram"] && ig != nil {
		caption := ig.Caption
		if caption == "" {
			caption = j.Spec.Text
		}
		if url := liveCaption(ctx, ig.Account, caption); url != "" {
			return fmt.Sprintf("instagram:%s: the same caption is already live at %s", ig.Account, url)
		}
	}
	return ""
}

// liveCaption returns the link to a recent post on the account with the same
// caption, or "".
func liveCaption(ctx context.Context, account, caption string) string {
	if strings.TrimSpace(caption) == "" {
		return ""
	}
	c, err := instagram.Open(account)
	if err != nil {
		log.Printf("duplicate check: instagram:%s: %v", account, err)
		return ""
	}
	recent, err := c.List(ctx, 25)
	if err != nil {
		log.Printf("duplicate check: instagram:%s recent posts: %v", account, err)
		return ""
	}
	for _, m := range recent {
		if queue.SameText(m.Caption, caption) {
			return m.Permalink
		}
	}
	return ""
}
