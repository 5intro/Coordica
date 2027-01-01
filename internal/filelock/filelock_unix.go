//go:build !windows

// Package filelock provides nonblocking process ownership of a local data
// directory. Keep the returned release function for the owner's whole lifetime.
package filelock

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

// Acquire opens a stable lock file and takes an exclusive lock. The file must
// not be deleted while an owner may exist; deletion permits another inode to
// be locked. The parent directory must already exist.
func Acquire(path string) (func(), error)         { return acquire(path, true) }
func AcquireExisting(path string) (func(), error) { return acquire(path, false) }
func acquire(path string, create bool) (func(), error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	if !create {
		info, e := f.Stat()
		before, pErr := os.Lstat(path)
		if e != nil || pErr != nil || !info.Mode().IsRegular() || !before.Mode().IsRegular() || info.Size() != 0 || !os.SameFile(info, before) {
			f.Close()
			return nil, errors.New("original lock is not an empty regular file")
		}
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %w", ErrBusy, err)
		}
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }) }, nil
}
