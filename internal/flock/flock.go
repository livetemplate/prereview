// Package flock is a cross-process exclusive file lock: several prereview
// servers (one per review) share the per-user library store, and a read-then-
// append (a version checkpoint's dedupe and sequence number, a log compaction)
// must not interleave between them. An in-process mutex can't see the others.
package flock

import (
	"errors"
	"os"
	"path/filepath"
)

// Lock takes an exclusive lock on path (created if missing), blocking until it
// is free, and returns the function that releases it. The lock is advisory:
// every writer of the guarded data must take it.
func Lock(path string) (unlock func(), err error) { return open(path, lockFile) }

// ErrLocked is returned by TryLock when another process holds the lock.
var ErrLocked = errors.New("locked by another process")

// TryLock is Lock that does not wait: it returns ErrLocked when the lock is
// held. Use it where waiting could last as long as the holder runs.
func TryLock(path string) (unlock func(), err error) { return open(path, tryLockFile) }

func open(path string, lock func(*os.File) error) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = unlockFile(f)
		_ = f.Close()
	}, nil
}
