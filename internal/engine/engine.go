// Package engine publishes jobs across platforms and runs the scheduler loop.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/oauth"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
)

// Publisher is all the engine needs from a platform. Adding X or Bluesky later
// means one new type with this method, nothing else changes.
type Publisher interface {
	Publish(ctx context.Context, s *post.Spec, vars map[string]string) (post.Result, error)
}

type Engine struct {
	// Open is lazy so commands like "queue ls" never need a login.
	Open   func(target string) (Publisher, error)
	Notify func(title, msg string)
	// Guard runs right before a job goes out, against a fresh read of the
	// queue. A non-empty answer holds the job instead of posting it.
	Guard func(ctx context.Context, j *queue.Job, jobs []*queue.Job) string
	// Publishing is told when a job starts going out (on) and when it's been
	// saved afterwards (off), so others can wait instead of cutting it off.
	Publishing func(j *queue.Job, on bool)
	// Hold, when it says yes, stops new jobs from starting this tick. A
	// reinstall uses it so the restart can't land in the middle of a post.
	Hold func() bool

	pubs map[string]Publisher
}

func (e *Engine) publisher(t string) (Publisher, error) {
	if p, ok := e.pubs[t]; ok {
		return p, nil
	}
	p, err := e.Open(t)
	if err != nil {
		return nil, err
	}
	if e.pubs == nil {
		e.pubs = map[string]Publisher{}
	}
	e.pubs[t] = p
	return p, nil
}

// Publish sends the job's remaining targets, in order, recording results on the job.
// only, if non-nil, limits which targets are attempted this round.
func (e *Engine) Publish(ctx context.Context, j *queue.Job, only []string) error {
	// a nil map here panics after the post is live, and the restart posts it again
	if j.Results == nil {
		j.Results = map[string]post.Result{}
	}
	if j.Errors == nil {
		j.Errors = map[string]string{}
	}
	var errs []error
	for _, t := range j.Remaining() {
		if only != nil && !slices.Contains(only, t) {
			continue
		}
		// earlier results feed {{youtube.url}} style placeholders
		vars := map[string]string{}
		for name, r := range j.Results {
			vars[name+".url"] = r.URL
			vars[name+".id"] = r.ID
		}
		// the history outlives a crash between posting and saving the queue
		if h, ok := history.Posted(j.ID, t); ok {
			delete(j.Errors, t)
			j.Results[t] = post.Result{ID: h.ID, URL: h.URL}
			log.Printf("job %s: %s already posted as %s, not posting again", j.ID, t, h.URL)
			continue
		}
		res, err := e.publishOne(ctx, t, &j.Spec, vars)
		if err != nil {
			j.Errors[t] = err.Error()
			errs = append(errs, fmt.Errorf("%s: %w", t, err))
			log.Printf("job %s: %s failed: %v", j.ID, t, err)
			continue
		}
		record(j.ID, t, &j.Spec, res) // first, so nothing below can lose it
		delete(j.Errors, t)
		j.Results[t] = res
		log.Printf("job %s: %s published %s", j.ID, t, res.URL)
		for _, w := range res.Warnings {
			log.Printf("job %s: %s warning: %s", j.ID, t, w)
		}
	}
	return errors.Join(errs...)
}

// record notes a published post in the local history. Best effort.
func record(job, t string, s *post.Spec, res post.Result) {
	e := history.Entry{At: time.Now(), Platform: t, Job: job, ID: res.ID, URL: res.URL}
	switch {
	case t == "linkedin" && s.LinkedIn != nil:
		e.Account, e.Text = or(s.LinkedIn.Account, "default"), s.LinkedIn.Text
	case t == "instagram" && s.Instagram != nil:
		e.Account, e.Text = s.Instagram.Account, s.Instagram.Caption
	case t == "youtube" && s.YouTube != nil:
		e.Account, e.Text = s.YouTube.Account, s.YouTube.Title
	}
	if err := history.Add(e); err != nil {
		log.Printf("history: %v", err)
	}
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (e *Engine) publishOne(ctx context.Context, t string, s *post.Spec, vars map[string]string) (post.Result, error) {
	p, err := e.publisher(t)
	if err != nil {
		return post.Result{}, err
	}
	return p.Publish(ctx, s, vars)
}

const maxAttempts = 5

// Settle decides what happens to a job after a publish round.
func (e *Engine) Settle(j *queue.Job, err error) {
	switch {
	case err == nil && len(j.Remaining()) == 0:
		j.Status = queue.Done
		e.notify("Posted", summary(j))
	case errors.Is(err, post.ErrMaybePosted):
		// checked before Offline: a timeout here may still have posted
		j.Status = queue.Failed
		e.notify("Check before retrying", fmt.Sprintf("job %s: %v. If it isn't live, run postr queue retry %s", j.ID, err, j.ID))
	case Offline(err):
		// no internet isn't the post's fault, so it doesn't use up an attempt
		j.NextTry = time.Now().Add(time.Minute)
	case errors.Is(err, oauth.ErrReauth):
		j.Status = queue.Failed
		e.notify("Login needed", fmt.Sprintf("job %s: %v. Run postr auth, then postr queue retry %s", j.ID, err, j.ID))
	default:
		j.Attempts++
		if j.Attempts >= maxAttempts {
			j.Status = queue.Failed
			e.notify("Post failed", fmt.Sprintf("job %s: %v", j.ID, err))
			return
		}
		// 2, 4, 8, 16 minutes
		j.NextTry = time.Now().Add(time.Duration(1<<j.Attempts) * time.Minute)
	}
}

func (e *Engine) publishing(j *queue.Job, on bool) {
	if e.Publishing != nil {
		e.Publishing(j, on)
	}
}

func (e *Engine) notify(title, msg string) {
	if e.Notify != nil {
		e.Notify(title, msg)
	}
}

func summary(j *queue.Job) string {
	var parts []string
	for _, t := range post.Order {
		if r, ok := j.Results[t]; ok {
			parts = append(parts, t+" "+r.URL)
		}
	}
	return strings.Join(parts, ", ")
}

// Offline reports whether every failure in err was a network-level error
// (DNS, refused, reset, timeout) as opposed to the API rejecting us.
func Offline(err error) bool {
	if err == nil {
		return false
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range multi.Unwrap() {
			if !Offline(e) {
				return false
			}
		}
		return true
	}
	var ne net.Error
	return errors.As(err, &ne)
}

// Tick publishes every due job once.
func (e *Engine) Tick(ctx context.Context, store *queue.Store) error {
	jobs, err := store.List()
	if err != nil {
		return err
	}
	now := time.Now()
	paused, err := queue.Paused()
	if err != nil {
		log.Printf("paused accounts: %v", err) // a broken file shouldn't stop everything
	}
	for _, j := range jobs {
		if !j.Due(now) || ctx.Err() != nil || j.Held(paused) {
			continue
		}
		if e.Hold != nil && e.Hold() {
			log.Printf("holding due jobs while postr is being reinstalled")
			return nil
		}
		if why := e.guard(ctx, store, j); why != "" {
			if err := store.Put(j); err != nil {
				return err
			}
			continue
		}
		log.Printf("job %s: publishing %v", j.ID, j.Remaining())
		e.publishing(j, true)
		perr := e.publishSafe(ctx, j)
		// shutting down mid-publish leaves the job pending without using an attempt
		if ctx.Err() == nil || errors.Is(perr, post.ErrMaybePosted) {
			e.Settle(j, perr)
		}
		// save even when shutting down, or a target that went out posts again
		err := store.Put(j)
		e.publishing(j, false)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// guard holds j as a duplicate when Guard objects. The queue is read again
// here, not taken from the start of the tick: a copy queued a moment ago, or
// a job this tick just posted, has to count.
func (e *Engine) guard(ctx context.Context, store *queue.Store, j *queue.Job) string {
	if e.Guard == nil || j.ForceDupe {
		return ""
	}
	jobs, err := store.List()
	if err != nil {
		log.Printf("job %s: duplicate check skipped, can't read the queue: %v", j.ID, err)
		return ""
	}
	why := e.Guard(ctx, j, jobs)
	if why == "" {
		return ""
	}
	if j.Errors == nil {
		j.Errors = map[string]string{}
	}
	for _, t := range j.Remaining() {
		j.Errors[t] = "held as a duplicate: " + why
	}
	j.Status, j.Duplicate = queue.Failed, true
	log.Printf("job %s: held as a duplicate: %s", j.ID, why)
	e.notify("Held a duplicate", fmt.Sprintf("job %s: %s. To post it anyway: postr queue retry %s", j.ID, why, j.ID))
	return why
}

// publishSafe turns a panic into a failed job. Crashing the scheduler instead
// leaves the job pending, and launchd's restart would post it again.
func (e *Engine) publishSafe(ctx context.Context, j *queue.Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("job %s: panic: %v\n%s", j.ID, r, debug.Stack())
			err = fmt.Errorf("%w: postr crashed: %v", post.ErrMaybePosted, r)
		}
	}()
	return e.Publish(ctx, j, nil)
}

// Run ticks until ctx is cancelled. A ticker keeps firing across laptop sleep,
// so overdue jobs go out on the first tick after wake.
func (e *Engine) Run(ctx context.Context, store *queue.Store, every time.Duration) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := e.Tick(ctx, store); err != nil && ctx.Err() == nil {
			log.Printf("tick: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
