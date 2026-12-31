package queue

import (
	"testing"
	"time"

	"github.com/nkapila6/postr/internal/post"
)

func li(text string) *post.Spec {
	return &post.Spec{Targets: []string{"linkedin"}, Text: text, LinkedIn: &post.LinkedInOpts{Account: "me"}}
}

func byID(t *testing.T, s *Store, id string) *Job {
	t.Helper()
	jobs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.ID == id {
			return j
		}
	}
	return nil
}

func TestDraftNeverDue(t *testing.T) {
	j := NewJob(li("x"))
	j.At = time.Now().Add(-time.Hour)
	j.ToDraft()
	if j.Due(time.Now()) {
		t.Fatal("an overdue draft is due; the scheduler would post it")
	}
	j.Schedule(time.Now().Add(-time.Minute))
	if !j.Due(time.Now()) {
		t.Fatal("a scheduled draft isn't due")
	}
}

func TestScheduleHeldPostsIt(t *testing.T) {
	j := NewJob(li("x"))
	j.Status, j.Duplicate, j.Attempts = Failed, true, 2
	j.Schedule(time.Now())
	if j.Status != Pending || j.Duplicate || !j.ForceDupe || j.Attempts != 0 {
		t.Fatalf("got status %s dup %v force %v attempts %d", j.Status, j.Duplicate, j.ForceDupe, j.Attempts)
	}
}

func TestDiffNothing(t *testing.T) {
	a := []*Job{NewJob(li("x"))}
	if Diff("none", a, a) != nil {
		t.Fatal("no change should give no undo")
	}
}

func TestUndo(t *testing.T) {
	home(t)
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	moved, gone, sent := NewJob(li("moved")), NewJob(li("gone")), NewJob(li("sent"))
	was := time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)
	moved.At, sent.At = was, was
	for _, j := range []*Job{moved, gone, sent} {
		if err := s.Add(j); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := s.List()
	added := NewJob(li("added"))
	s.Update(func(jobs []*Job) ([]*Job, error) {
		var out []*Job
		for _, j := range jobs {
			switch j.ID {
			case moved.ID, sent.ID:
				j.At = was.AddDate(0, 0, 3)
			case gone.ID:
				continue
			}
			out = append(out, j)
		}
		return append(out, added), nil
	})
	after, _ := s.List()
	u := Diff("move", before, after)
	if u == nil || len(u.Before) != 4 {
		t.Fatalf("want 4 touched jobs, got %+v", u)
	}
	// the scheduler sends one before the undo
	s.Edit(sent.ID, func(j *Job) error { j.Status = Done; return nil })

	restored, removed, skipped, err := s.Undo(u)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored) != 2 || removed != 1 || skipped != 1 {
		t.Fatalf("restored %d removed %d skipped %d", len(restored), removed, skipped)
	}
	if j := byID(t, s, moved.ID); j == nil || !j.At.Equal(was) {
		t.Fatalf("moved job not back: %+v", j)
	}
	if byID(t, s, gone.ID) == nil {
		t.Fatal("removed job not back")
	}
	if byID(t, s, added.ID) != nil {
		t.Fatal("added job still there")
	}
	if j := byID(t, s, sent.ID); j.Status != Done || j.At.Equal(was) {
		t.Fatal("undo touched a post that went out since; it could go out twice")
	}
}
