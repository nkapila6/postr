package feed

import (
	"sort"

	"github.com/nkapila6/postr/internal/queue"
)

// Upcoming is how many posts wait in the queue and the soonest n of them.
func Upcoming(n int) (waiting int, next []*queue.Job) {
	store, err := queue.Open()
	if err != nil {
		return 0, nil
	}
	jobs, _ := store.List()
	sort.Slice(jobs, func(a, b int) bool { return jobs[a].At.Before(jobs[b].At) })
	for _, j := range jobs {
		if j.Status == queue.Pending {
			waiting++
			if len(next) < n {
				next = append(next, j)
			}
		}
	}
	return waiting, next
}
