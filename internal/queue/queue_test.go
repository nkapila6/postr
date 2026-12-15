package queue

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nkapila6/postr/internal/history"
	"github.com/nkapila6/postr/internal/post"
)

func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("POSTR_HOME", dir)
	return dir
}

func carousel(caption string) *post.Spec {
	return &post.Spec{
		Targets: []string{"instagram"},
		Instagram: &post.InstagramOpts{
			Account:  "nkyapsai",
			Caption:  caption,
			Carousel: []string{"/x/posts/14-mcpsurfr-journey/slide-01.png", "/x/posts/14-mcpsurfr-journey/slide-02.png"},
		},
	}
}

// 5ef46f2: omitempty drops empty maps on write, a nil map then panicked after
// the post was live and the restart posted it again.
func TestReadInitsNilMaps(t *testing.T) {
	dir := home(t)
	raw := `[{"id":"a1","spec":{"targets":["instagram"],"text":"hi"},"status":"pending","at":"2026-12-15T13:00:00Z","attempts":0}]`
	if err := os.WriteFile(filepath.Join(dir, "queue.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if jobs[0].Results == nil || jobs[0].Errors == nil {
		t.Fatalf("maps not initialised: %+v", jobs[0])
	}
}

func TestRetry(t *testing.T) {
	j := NewJob(carousel("x"))
	j.Status, j.Attempts, j.NextTry = Failed, 5, time.Now()
	j.Retry()
	if j.Status != Pending || j.Attempts != 0 || !j.NextTry.IsZero() {
		t.Fatalf("not reset: %+v", j)
	}
	if j.ForceDupe {
		t.Fatal("a plain retry must not skip the duplicate check")
	}

	j.Status, j.Duplicate = Failed, true
	j.Retry()
	if j.Duplicate || !j.ForceDupe {
		t.Fatalf("retrying a held duplicate should force it: %+v", j)
	}
}

// Queued copies are hits but not posted ones. The scheduler's guard only
// acts on posted hits, or two identical queued jobs would hold each other.
func TestHitsPostedOnlyForDoneJobs(t *testing.T) {
	home(t)
	s := carousel("My side project, 21 months later.")
	queued := NewJob(s)
	done := NewJob(s)
	done.Status = Done
	done.Results["instagram"] = post.Result{ID: "181", URL: "https://www.instagram.com/p/x/"}

	hits := Hits([]*Job{queued}, s, "")
	if len(hits) != 1 || hits[0].Posted {
		t.Fatalf("queued copy: got %+v", hits)
	}
	hits = Hits([]*Job{done}, s, "")
	if len(hits) != 1 || !hits[0].Posted || hits[0].PostID != "181" {
		t.Fatalf("posted copy: got %+v", hits)
	}
	if hits := Hits([]*Job{done}, s, done.ID); len(hits) != 0 {
		t.Fatalf("a job must not match itself: %+v", hits)
	}
}

// Same caption, different media still counts.
func TestHitsSameText(t *testing.T) {
	home(t)
	a := carousel("My side project, 21 months later.")
	b := carousel("  my SIDE project,   21 months later. ")
	b.Instagram.Carousel = []string{"/other/dir/cover.png"}
	done := NewJob(a)
	done.Status = Done
	done.Results["instagram"] = post.Result{ID: "181"}
	hits := Hits([]*Job{done}, b, "")
	if len(hits) != 1 || !hits[0].Posted {
		t.Fatalf("got %+v", hits)
	}
}

// 3ff5e7b: a post deleted by hand stops counting as a duplicate.
func TestHitsSkipsDeletedPosts(t *testing.T) {
	home(t)
	s := carousel("x")
	done := NewJob(s)
	done.Status = Done
	done.Results["instagram"] = post.Result{ID: "181"}
	if err := history.Add(history.Entry{At: time.Now(), Platform: "instagram", Account: "nkyapsai", ID: "181"}); err != nil {
		t.Fatal(err)
	}
	if err := history.MarkDeleted("instagram", "181"); err != nil {
		t.Fatal(err)
	}
	for _, h := range Hits([]*Job{done}, s, "") {
		if h.PostID == "181" {
			t.Fatalf("deleted post still a hit: %+v", h)
		}
	}
}

// Posts made outside the queue only leave history behind.
func TestHitsFromHistory(t *testing.T) {
	home(t)
	s := carousel("posted from the cli")
	if err := history.Add(history.Entry{At: time.Now(), Platform: "instagram", Account: "nkyapsai", ID: "99", Text: "Posted from the CLI"}); err != nil {
		t.Fatal(err)
	}
	hits := Hits(nil, s, "")
	if len(hits) != 1 || !hits[0].Posted || hits[0].PostID != "99" {
		t.Fatalf("got %+v", hits)
	}
}

func TestSameText(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"Hello  World", "hello world", true},
		{"hello\nworld", "hello world", true},
		{"hello", "hello there", false},
		{"", "", false},
		{"   ", "", false},
	}
	for _, c := range cases {
		if got := SameText(c.a, c.b); got != c.want {
			t.Errorf("SameText(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
