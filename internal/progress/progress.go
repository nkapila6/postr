// Package progress tracks the one upload in flight so the app can draw a bar.
// Uploads run one at a time, so a single slot is enough.
package progress

import (
	"io"
	"sync"
	"time"
)

type State struct {
	Label       string
	Done, Total int64
	Start       time.Time
}

var (
	mu  sync.Mutex
	cur *State
)

// Start begins tracking a new upload of total bytes.
func Start(label string, total int64) {
	mu.Lock()
	cur = &State{Label: label, Total: total, Start: time.Now()}
	mu.Unlock()
}

// Set records how many bytes have gone up.
func Set(done int64) {
	mu.Lock()
	if cur != nil {
		cur.Done = min(done, cur.Total)
	}
	mu.Unlock()
}

func Finish() {
	mu.Lock()
	cur = nil
	mu.Unlock()
}

// Get returns the upload in flight, if there is one.
func Get() (State, bool) {
	mu.Lock()
	defer mu.Unlock()
	if cur == nil {
		return State{}, false
	}
	return *cur, true
}

// Reader reports bytes as they're read from R, counted from Base.
type Reader struct {
	R    io.Reader
	Base int64
	n    int64
}

func (r *Reader) Read(p []byte) (int, error) {
	n, err := r.R.Read(p)
	r.n += int64(n)
	Set(r.Base + r.n)
	return n, err
}
