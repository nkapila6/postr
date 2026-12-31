package queue

import (
	"encoding/json"
	"slices"
)

// Undo holds the jobs as they were before a change: nil means the change
// created that job.
type Undo struct {
	Label  string
	Before map[string]*Job
}

func copyJob(j *Job) *Job {
	b, _ := json.Marshal(j)
	var c Job
	json.Unmarshal(b, &c)
	return &c
}

// Diff records what a change touched, nil if nothing.
func Diff(label string, before, after []*Job) *Undo {
	old := map[string]*Job{}
	for _, j := range before {
		old[j.ID] = j
	}
	u := &Undo{Label: label, Before: map[string]*Job{}}
	seen := map[string]bool{}
	for _, j := range after {
		seen[j.ID] = true
		o, ok := old[j.ID]
		if !ok {
			u.Before[j.ID] = nil
			continue
		}
		a, _ := json.Marshal(j)
		b, _ := json.Marshal(o)
		if string(a) != string(b) {
			u.Before[j.ID] = copyJob(o)
		}
	}
	for id, o := range old {
		if !seen[id] {
			u.Before[id] = copyJob(o)
		}
	}
	if len(u.Before) == 0 {
		return nil
	}
	return u
}

// Undo puts the touched jobs back and returns the ones it put back in
// place. Anything posted since is left alone, so an undo can never make a
// post go out twice.
func (s *Store) Undo(u *Undo) (restored []*Job, removed, skipped int, err error) {
	err = s.Update(func(jobs []*Job) ([]*Job, error) {
		for id, b := range u.Before {
			i := slices.IndexFunc(jobs, func(j *Job) bool { return j.ID == id })
			switch {
			case i >= 0 && jobs[i].Status == Done && (b == nil || b.Status != Done):
				skipped++ // went out in the meantime
			case b == nil && i >= 0:
				jobs = slices.Delete(jobs, i, i+1)
				removed++
			case b == nil:
			case i >= 0:
				jobs[i] = b
				restored = append(restored, b)
			default:
				jobs = append(jobs, b)
				restored = append(restored, b)
			}
		}
		return jobs, nil
	})
	return restored, removed, skipped, err
}
