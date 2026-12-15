package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
)

type fakePub struct {
	calls int
	fn    func(ctx context.Context, s *post.Spec) (post.Result, error)
}

func (f *fakePub) Publish(ctx context.Context, s *post.Spec, _ map[string]string) (post.Result, error) {
	f.calls++
	if f.fn != nil {
		return f.fn(ctx, s)
	}
	return post.Result{ID: "id", URL: "https://www.instagram.com/p/x/"}, nil
}

func setup(t *testing.T, pub *fakePub) (*Engine, *queue.Store) {
	t.Helper()
	t.Setenv("POSTR_HOME", t.TempDir())
	store, err := queue.Open()
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Open: func(string) (Publisher, error) { return pub, nil }}
	return e, store
}

func due(t *testing.T, store *queue.Store, caption string) *queue.Job {
	t.Helper()
	at := time.Now().Add(-time.Minute)
	j := queue.NewJob(&post.Spec{
		Targets:   []string{"instagram"},
		At:        &at,
		Instagram: &post.InstagramOpts{Account: "nkyapsai", Caption: caption, Media: "/x/post/cover.jpg"},
	})
	if err := store.Add(j); err != nil {
		t.Fatal(err)
	}
	return j
}

func get(t *testing.T, store *queue.Store, id string) *queue.Job {
	t.Helper()
	jobs, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.ID == id {
			return j
		}
	}
	t.Fatalf("job %s not in queue", id)
	return nil
}

// postedGuard is the scheduler's rule without the live account lookup.
func postedGuard(_ context.Context, j *queue.Job, jobs []*queue.Job) string {
	for _, h := range queue.Hits(jobs, &j.Spec, j.ID) {
		if h.Posted {
			return h.Text
		}
	}
	return ""
}

func TestGuardHoldsJob(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	e.Guard = func(context.Context, *queue.Job, []*queue.Job) string { return "already live" }
	j := due(t, store, "x")
	if err := e.Tick(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if pub.calls != 0 {
		t.Fatalf("published %d times, want 0", pub.calls)
	}
	got := get(t, store, j.ID)
	if got.Status != queue.Failed || !got.Duplicate || got.Errors["instagram"] == "" {
		t.Fatalf("not held: %+v", got)
	}
}

// 2026-12-15: four "Post again" copies of one carousel all went out in one
// tick. The guard has to see the job posted earlier in the same tick.
func TestGuardSeesJobPostedThisTick(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	e.Guard = postedGuard
	first := due(t, store, "My side project, 21 months later.")
	var copies []*queue.Job
	for range 4 {
		copies = append(copies, due(t, store, "My side project, 21 months later."))
	}
	if err := e.Tick(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if pub.calls != 1 {
		t.Fatalf("published %d times, want 1", pub.calls)
	}
	if get(t, store, first.ID).Status != queue.Done {
		t.Fatal("first job should be done")
	}
	for _, c := range copies {
		if got := get(t, store, c.ID); got.Status != queue.Failed || !got.Duplicate {
			t.Fatalf("copy %s not held: %+v", c.ID, got)
		}
	}
}

// Identical queued jobs must not hold each other before either went out.
func TestGuardIgnoresQueuedCopies(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	e.Guard = postedGuard
	j := due(t, store, "same")
	later := time.Now().Add(time.Hour)
	other := queue.NewJob(&j.Spec)
	other.At = later
	if err := store.Add(other); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if pub.calls != 1 || get(t, store, j.ID).Status != queue.Done {
		t.Fatalf("due job should go out, calls=%d", pub.calls)
	}
}

// Retry on a held duplicate means post it anyway.
func TestRetriedDuplicateSkipsGuard(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	e.Guard = func(context.Context, *queue.Job, []*queue.Job) string { return "already live" }
	j := due(t, store, "x")
	e.Tick(context.Background(), store)
	if err := store.Edit(j.ID, func(j *queue.Job) error { j.Retry(); return nil }); err != nil {
		t.Fatal(err)
	}
	e.Tick(context.Background(), store)
	if pub.calls != 1 || get(t, store, j.ID).Status != queue.Done {
		t.Fatalf("forced retry should post, calls=%d", pub.calls)
	}
}

// 5ef46f2: a job with nil maps used to panic after the post was live.
func TestPublishNilMaps(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	j.Results, j.Errors = nil, nil
	if err := e.Publish(context.Background(), j, nil); err != nil {
		t.Fatal(err)
	}
	if j.Results["instagram"].ID != "id" {
		t.Fatalf("result not recorded: %+v", j.Results)
	}
}

// c350dcd: the history entry is written before the queue is saved, so a crash
// in between doesn't post it again on restart.
func TestPublishSkipsWhatHistorySaysWentOut(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	if err := history.Add(history.Entry{At: time.Now(), Platform: "instagram", Job: j.ID, ID: "181", URL: "https://www.instagram.com/p/a/"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Publish(context.Background(), j, nil); err != nil {
		t.Fatal(err)
	}
	if pub.calls != 0 || j.Results["instagram"].ID != "181" {
		t.Fatalf("calls=%d results=%+v", pub.calls, j.Results)
	}
}

func TestPublishRecordsHistory(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	if err := e.Publish(context.Background(), j, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := history.Posted(j.ID, "instagram"); !ok {
		t.Fatal("no history entry for the published post")
	}
}

// c350dcd and today's restarts: shutting down mid-publish leaves the job
// pending without using an attempt, and it's saved.
func TestShutdownMidPublish(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pub := &fakePub{fn: func(ctx context.Context, _ *post.Spec) (post.Result, error) {
		cancel()
		return post.Result{}, context.Canceled
	}}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	if err := e.Tick(ctx, store); !errors.Is(err, context.Canceled) {
		t.Fatalf("Tick = %v, want context.Canceled", err)
	}
	got := get(t, store, j.ID)
	if got.Status != queue.Pending || got.Attempts != 0 {
		t.Fatalf("got %+v", got)
	}
}

// c350dcd: a timeout on the final publish call may have posted, so no retry.
func TestMaybePostedIsNotRetried(t *testing.T) {
	pub := &fakePub{fn: func(context.Context, *post.Spec) (post.Result, error) {
		return post.Result{}, post.ErrMaybePosted
	}}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	e.Tick(context.Background(), store)
	if got := get(t, store, j.ID); got.Status != queue.Failed {
		t.Fatalf("got %+v", got)
	}
}

// c350dcd: a panic fails the job instead of crashing into a launchd restart.
func TestPanicFailsJob(t *testing.T) {
	pub := &fakePub{fn: func(context.Context, *post.Spec) (post.Result, error) { panic("boom") }}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	if err := e.Tick(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if got := get(t, store, j.ID); got.Status != queue.Failed {
		t.Fatalf("got %+v", got)
	}
}

// Like today's "no such host" from the tunnel: offline doesn't use an attempt.
func TestOfflineKeepsAttempts(t *testing.T) {
	pub := &fakePub{fn: func(context.Context, *post.Spec) (post.Result, error) {
		return post.Result{}, &net.DNSError{Err: "no such host", Name: "x.trycloudflare.com", IsNotFound: true}
	}}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	e.Tick(context.Background(), store)
	got := get(t, store, j.ID)
	if got.Status != queue.Pending || got.Attempts != 0 || got.NextTry.IsZero() {
		t.Fatalf("got %+v", got)
	}
}

func TestFailuresBackOffThenFail(t *testing.T) {
	e := &Engine{}
	j := queue.NewJob(&post.Spec{Targets: []string{"instagram"}})
	for i := 1; i < maxAttempts; i++ {
		e.Settle(j, errors.New("api said no"))
		if j.Status != queue.Pending || j.Attempts != i {
			t.Fatalf("attempt %d: %+v", i, j)
		}
	}
	e.Settle(j, errors.New("api said no"))
	if j.Status != queue.Failed {
		t.Fatalf("should fail after %d attempts: %+v", maxAttempts, j)
	}
}

// A reinstall holds new jobs so the restart can't land mid-post.
func TestHoldStopsNewJobs(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	e.Hold = func() bool { return true }
	j := due(t, store, "x")
	if err := e.Tick(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if pub.calls != 0 || get(t, store, j.ID).Status != queue.Pending {
		t.Fatalf("held tick posted: calls=%d", pub.calls)
	}
}

// The publishing mark must be cleared only after the job is saved, or an
// install could restart between posting and saving.
func TestPublishingHookWrapsSave(t *testing.T) {
	pub := &fakePub{}
	e, store := setup(t, pub)
	j := due(t, store, "x")
	var events []string
	e.Publishing = func(pj *queue.Job, on bool) {
		saved := get(t, store, j.ID).Status
		events = append(events, fmt.Sprintf("%v:%s", on, saved))
	}
	if err := e.Tick(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	want := []string{"true:pending", "false:done"}
	if fmt.Sprint(events) != fmt.Sprint(want) {
		t.Fatalf("events %v, want %v", events, want)
	}
}
