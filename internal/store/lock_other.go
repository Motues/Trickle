//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package store

import (
	"fmt"
	"os"
)

// fileLock falls back to an exclusive-create lock file on platforms without
// flock or LockFileEx. A stale file after a crash must be removed manually.
type fileLock struct {
	f *os.File
}

func lockDatabaseFile(lockPath string) (*fileLock, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return nil, fmt.Errorf("%w: %s (another Trickle instance is using it)", ErrDatabaseLocked, lockPath)
		}
		return nil, fmt.Errorf("store: open lock file %s: %w", lockPath, err)
	}
	return &fileLock{f: f}, nil
}

func (l *fileLock) release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close()
	_ = os.Remove(l.f.Name())
	l.f = nil
	return err
}
