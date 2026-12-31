package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
	"github.com/nkapila6/postr/internal/youtube"
)

var errYTLive = errors.New("already public on YouTube, so YouTube keeps it")

// ytRetime keeps YouTube in step when a post's time changes. postr uploads
// to YouTube as soon as a post is queued and lets YouTube release it, so
// moving the post in the queue alone would leave YouTube on the old time.
// at nil (a draft) takes the release away and keeps the video private.
func ytRetime(ctx context.Context, j *queue.Job, at *time.Time) error {
	r, ok := j.Results["youtube"]
	if !ok || r.ID == "" || j.Spec.YouTube == nil {
		return nil // not uploaded yet: the scheduler uploads it on time
	}
	c, err := youtube.Open(j.Spec.YouTube.Account)
	if err != nil {
		return err
	}
	live := false
	err = c.Update(ctx, r.ID, func(_, st map[string]any) {
		if st["privacyStatus"] == "public" {
			live = true
			return
		}
		st["privacyStatus"] = "private"
		switch {
		case at == nil:
			delete(st, "publishAt")
		case time.Until(*at) < 2*time.Minute:
			// YouTube refuses a release time in the past: out it goes now
			delete(st, "publishAt")
			st["privacyStatus"] = "public"
		default:
			st["publishAt"] = at.UTC().Format(time.RFC3339)
		}
	})
	if live {
		return errYTLive
	}
	return err
}

// retimeMoved tells YouTube about posts whose time changed, after the
// queue has been written. Problems are reported, not fatal: the queue
// change stands either way.
func retimeMoved(jobs []*queue.Job) []string {
	var warns []string
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, j := range jobs {
		var at *time.Time
		if j.Status == queue.Pending {
			t := j.At
			at = &t
		}
		if err := ytRetime(ctx, j, at); err != nil {
			warns = append(warns, fmt.Sprintf("%s: YouTube: %v", j.ID, err))
		}
	}
	return warns
}

// goingOut is the job the scheduler is sending right now, or "". Changing
// it mid-send does nothing useful: the scheduler marks it posted after.
func goingOut() string {
	if p, ok := status.Publishing(time.Now()); ok {
		return p.Job
	}
	return ""
}

func matchIDs(ids []string) func(*queue.Job) bool {
	return func(j *queue.Job) bool {
		for _, id := range ids {
			if id != "" && strings.HasPrefix(j.ID, id) {
				return true
			}
		}
		return false
	}
}

// draftJobs takes the picked waiting or failed posts off the schedule.
func draftJobs(store *queue.Store, pick func(*queue.Job) bool) ([]*queue.Job, error) {
	var changed []*queue.Job
	busy := goingOut()
	err := store.Update(func(jobs []*queue.Job) ([]*queue.Job, error) {
		for _, j := range jobs {
			if (j.Status == queue.Pending || j.Status == queue.Failed || j.Status == queue.Draft) && j.ID != busy && pick(j) {
				j.ToDraft()
				changed = append(changed, j)
			}
		}
		return jobs, nil
	})
	return changed, err
}

// scheduleJobs puts the picked drafts (or waiting or failed posts) at at.
func scheduleJobs(store *queue.Store, at time.Time, pick func(*queue.Job) bool) ([]*queue.Job, error) {
	var changed []*queue.Job
	busy := goingOut()
	err := store.Update(func(jobs []*queue.Job) ([]*queue.Job, error) {
		for _, j := range jobs {
			if j.Status != queue.Done && j.ID != busy && pick(j) {
				j.Schedule(at)
				changed = append(changed, j)
			}
		}
		return jobs, nil
	})
	return changed, err
}

// queueDrafts handles postr queue draft and postr queue schedule.
func queueDrafts(store *queue.Store, sub string, args []string) (bool, error) {
	switch sub {
	case "draft":
		if len(args) == 0 {
			return true, errors.New("usage: postr queue draft ID...")
		}
		js, err := draftJobs(store, matchIDs(args))
		if err != nil {
			return true, err
		}
		if len(js) == 0 {
			return true, errors.New("nothing waiting or failed with that ID (a post going out right now can't change)")
		}
		printWarns(retimeMoved(js))
		fmt.Printf("%s now a draft; postr queue schedule ID WHEN puts it back\n", plural(len(js), "post"))
		return true, nil
	case "schedule":
		if len(args) < 2 {
			return true, errors.New("usage: postr queue schedule ID... WHEN (2026-01-05 10:00, tomorrow 9am, now)")
		}
		when := args[len(args)-1]
		at := time.Now()
		if when != "now" {
			t, err := parseAt(when)
			if err != nil {
				return true, err
			}
			if t != nil {
				at = *t
			}
		}
		js, err := scheduleJobs(store, at, matchIDs(args[:len(args)-1]))
		if err != nil {
			return true, err
		}
		if len(js) == 0 {
			return true, errors.New("no post with that ID that hasn't gone out (a post going out right now can't change)")
		}
		printWarns(retimeMoved(js))
		fmt.Printf("%s scheduled for %s\n", plural(len(js), "post"), at.Local().Format("Mon 2 Jan 15:04"))
		warnNoDaemon()
		return true, nil
	}
	return false, nil
}

func printWarns(ws []string) {
	for _, w := range ws {
		fmt.Println("warning:", w)
	}
}
