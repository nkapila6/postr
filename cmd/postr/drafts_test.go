package main

import (
	"testing"
	"time"

	"github.com/nkapila6/postr/internal/post"
	"github.com/nkapila6/postr/internal/queue"
	"github.com/nkapila6/postr/internal/status"
)

func draftStore(t *testing.T) (*queue.Store, map[string]*queue.Job) {
	t.Helper()
	t.Setenv("POSTR_HOME", t.TempDir())
	s, err := queue.Open()
	if err != nil {
		t.Fatal(err)
	}
	jobs := map[string]*queue.Job{}
	for _, st := range []string{queue.Pending, queue.Failed, queue.Done, queue.Draft} {
		j := queue.NewJob(&post.Spec{Targets: []string{"linkedin"}, Text: st, LinkedIn: &post.LinkedInOpts{Account: "me"}})
		j.Status, j.At = st, time.Now().Add(time.Hour)
		if err := s.Add(j); err != nil {
			t.Fatal(err)
		}
		jobs[st] = j
	}
	return s, jobs
}

func statuses(t *testing.T, s *queue.Store) map[string]string {
	t.Helper()
	jobs, _ := s.List()
	out := map[string]string{}
	for _, j := range jobs {
		out[j.Spec.Text] = j.Status
	}
	return out
}

func TestDraftJobs(t *testing.T) {
	s, _ := draftStore(t)
	js, err := draftJobs(s, func(*queue.Job) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(js) != 3 {
		t.Fatalf("drafted %d, want pending, failed and the draft itself", len(js))
	}
	got := statuses(t, s)
	if got[queue.Done] != queue.Done {
		t.Fatal("a posted job became a draft")
	}
	for _, st := range []string{queue.Pending, queue.Failed, queue.Draft} {
		if got[st] != queue.Draft {
			t.Fatalf("%s job is %s, want draft", st, got[st])
		}
	}
}

func TestScheduleJobs(t *testing.T) {
	s, _ := draftStore(t)
	at := time.Date(2027, 3, 1, 9, 30, 0, 0, time.Local)
	js, err := scheduleJobs(s, at, func(*queue.Job) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(js) != 3 {
		t.Fatalf("scheduled %d, want all but the posted one", len(js))
	}
	jobs, _ := s.List()
	for _, j := range jobs {
		if j.Status == queue.Done {
			continue
		}
		if j.Status != queue.Pending || !j.At.Equal(at) {
			t.Fatalf("%s: status %s at %v", j.Spec.Text, j.Status, j.At)
		}
	}
}

func TestGoingOutIsLeftAlone(t *testing.T) {
	s, jobs := draftStore(t)
	p := jobs[queue.Pending]
	status.SetPublishing(p, true) // this process stands in for the scheduler
	defer status.SetPublishing(p, false)
	if goingOut() != p.ID {
		t.Fatal("the publishing mark isn't read")
	}
	draftJobs(s, func(*queue.Job) bool { return true })
	if got := statuses(t, s); got[queue.Pending] != queue.Pending {
		t.Fatalf("the post going out became %s", got[queue.Pending])
	}
	if n, _ := shiftJobs(s, time.Hour, func(*queue.Job) bool { return true }); n != 0 {
		t.Fatalf("moved %d; the one going out (the only pending one) should stay", n)
	}
}

func TestRetimeSkipsWhatYouTubeDoesntHave(t *testing.T) {
	j := queue.NewJob(&post.Spec{Targets: []string{"youtube"}, YouTube: &post.YouTubeOpts{Account: "nobody", Title: "x"}})
	if err := ytRetime(t.Context(), j, nil); err != nil {
		t.Fatalf("not uploaded yet should be a no-op, got %v", err)
	}
}

func TestMatchIDs(t *testing.T) {
	m := matchIDs([]string{"ab", ""})
	if !m(&queue.Job{ID: "abcd1234"}) || m(&queue.Job{ID: "ba"}) {
		t.Fatal("prefix match wrong")
	}
	if matchIDs([]string{""})(&queue.Job{ID: "x"}) {
		t.Fatal("an empty ID matched everything")
	}
}
