package store

import (
	"os"
	"path/filepath"
	"syscall"
)

// Locked runs fn holding an exclusive flock on <root>/.lock. The lock is
// per open file, so it excludes other processes and other Stores alike.
func (s Store) Locked(fn func() error) error {
	if err := os.MkdirAll(s.Root, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.Root, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}
