//go:build unix

package queue

import (
	"errors"
	"os"
	"syscall"
)

// ErrLocked means another process holds the lock (only returned when wait is false).
var ErrLocked = errors.New("locked by another process")

// LockFile takes an exclusive flock on path. The OS drops it if the process dies,
// so a crash can never leave a stale lock behind.
func LockFile(path string, wait bool) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
