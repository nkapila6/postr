// Package queue persists posts as jobs in a single JSON file.
// A file is plenty at personal scale and keeps postr dependency-free.
package queue

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/nkapila6/postr/internal/config"
	"github.com/nkapila6/postr/internal/post"
)

const (
	Pending = "pending"
	Done    = "done"
	Failed  = "failed"
	// Draft: kept for later; the scheduler never posts it (Due wants Pending)
	Draft = "draft"
)

type Job struct {
	ID       string                 `json:"id"`
	Spec     post.Spec              `json:"spec"`
	Status   string                 `json:"status"`
	At       time.Time              `json:"at"`
	NextTry  time.Time              `json:"next_try,omitzero"`
	Attempts int                    `json:"attempts"`
	Results  map[string]post.Result `json:"results,omitempty"`
	Errors   map[string]string      `json:"errors,omitempty"`
	// Duplicate: the scheduler held it because the same post is already up.
	// ForceDupe: someone retried it anyway, so post it regardless.
	Duplicate bool      `json:"duplicate,omitempty"`
	ForceDupe bool      `json:"force_dupe,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
}

func NewJob(s *post.Spec) *Job {
	b := make([]byte, 4)
	rand.Read(b)
	now := time.Now()
	at := now
	if s.At != nil {
		at = *s.At
	}
	return &Job{
		ID:      hex.EncodeToString(b),
		Spec:    *s,
		Status:  Pending,
		At:      at,
		Results: map[string]post.Result{},
		Errors:  map[string]string{},
		Created: now,
		Updated: now,
	}
}

// Due reports whether the runner should pick this job up. Overdue jobs count,
// which is how posts missed while the laptop slept go out on wake.
// Retry puts a failed job back in line. Retrying one held as a duplicate
// means you want it posted anyway.
func (j *Job) Retry() {
	j.Status, j.Attempts, j.NextTry = Pending, 0, time.Time{}
	if j.Duplicate {
		j.Duplicate, j.ForceDupe = false, true
	}
}

// ToDraft takes a waiting or failed job off the schedule.
func (j *Job) ToDraft() {
	j.Status, j.Attempts, j.NextTry, j.Updated = Draft, 0, time.Time{}, time.Now()
}

// Schedule puts a job (a draft, say) in line for at.
func (j *Job) Schedule(at time.Time) {
	j.Status, j.At, j.Attempts, j.NextTry, j.Updated = Pending, at, 0, time.Time{}, time.Now()
	if j.Duplicate {
		j.Duplicate, j.ForceDupe = false, true
	}
}

func (j *Job) Due(now time.Time) bool {
	return j.Status == Pending && !j.At.After(now) && !j.NextTry.After(now)
}

// Remaining lists targets that haven't succeeded yet, in publish order.
func (j *Job) Remaining() []string {
	var out []string
	for _, t := range post.Order {
		if _, ok := j.Results[t]; j.Spec.Has(t) && !ok {
			out = append(out, t)
		}
	}
	return out
}

type Store struct {
	path string
}

func Open() (*Store, error) {
	p, err := config.Path("queue.json")
	if err != nil {
		return nil, err
	}
	return &Store{path: p}, nil
}

// Update runs fn on the job list under an exclusive file lock and saves the result.
// Every write goes through here so the daemon and CLI never clobber each other.
func (s *Store) Update(fn func(jobs []*Job) ([]*Job, error)) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	jobs, err := s.read()
	if err != nil {
		return err
	}
	jobs, err = fn(jobs)
	if err != nil {
		return err
	}
	return s.write(jobs)
}

// List returns a snapshot of all jobs.
func (s *Store) List() ([]*Job, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.read()
}

func (s *Store) Add(j *Job) error {
	return s.Update(func(jobs []*Job) ([]*Job, error) { return append(jobs, j), nil })
}

// Put replaces a job by id. A job deleted meanwhile stays deleted.
func (s *Store) Put(j *Job) error {
	return s.Update(func(jobs []*Job) ([]*Job, error) {
		if i := index(jobs, j.ID); i >= 0 {
			j.Updated = time.Now()
			jobs[i] = j
		}
		return jobs, nil
	})
}

var ErrNotFound = errors.New("no such job")

// Edit applies fn to one job by id (or unique id prefix).
func (s *Store) Edit(id string, fn func(j *Job) error) error {
	return s.Update(func(jobs []*Job) ([]*Job, error) {
		i, err := find(jobs, id)
		if err != nil {
			return nil, err
		}
		jobs[i].Updated = time.Now()
		return jobs, fn(jobs[i])
	})
}

func (s *Store) Remove(id string) error {
	return s.Update(func(jobs []*Job) ([]*Job, error) {
		i, err := find(jobs, id)
		if err != nil {
			return nil, err
		}
		return slices.Delete(jobs, i, i+1), nil
	})
}

func index(jobs []*Job, id string) int {
	return slices.IndexFunc(jobs, func(j *Job) bool { return j.ID == id })
}

func find(jobs []*Job, prefix string) (int, error) {
	hit := -1
	for i, j := range jobs {
		if len(prefix) > 0 && len(j.ID) >= len(prefix) && j.ID[:len(prefix)] == prefix {
			if hit >= 0 {
				return -1, fmt.Errorf("id %q is ambiguous", prefix)
			}
			hit = i
		}
	}
	if hit < 0 {
		return -1, fmt.Errorf("%w: %s", ErrNotFound, prefix)
	}
	return hit, nil
}

func (s *Store) read() ([]*Job, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var jobs []*Job
	if err := json.Unmarshal(data, &jobs); err != nil {
		return nil, fmt.Errorf("%s is corrupt: %w", s.path, err)
	}
	// omitempty drops empty maps on write, so they come back nil
	for _, j := range jobs {
		if j.Results == nil {
			j.Results = map[string]post.Result{}
		}
		if j.Errors == nil {
			j.Errors = map[string]string{}
		}
	}
	return jobs, nil
}

func (s *Store) write(jobs []*Job) error {
	data, err := json.MarshalIndent(jobs, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) lock() (func(), error) {
	return LockFile(filepath.Join(filepath.Dir(s.path), "queue.lock"), true)
}
