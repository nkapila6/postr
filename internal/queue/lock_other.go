//go:build !unix

package queue

import "errors"

var ErrLocked = errors.New("locked by another process")

// LockFile is a no-op off unix. Fine for a single user who doesn't run two daemons.
func LockFile(path string, wait bool) (func(), error) {
	return func() {}, nil
}
