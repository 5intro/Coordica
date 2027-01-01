//go:build windows

package filelock

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
)

// Acquire takes an exclusive, non-inheritable file handle. A competing owner
// receives a sharing violation immediately. Keep the file instead of deleting
// it on release. The parent directory must already exist.
func Acquire(path string) (func(), error) { return acquire(path, syscall.OPEN_ALWAYS, false) }

// AcquireExisting never creates a new lock, and refuses a reparse point.
// Offline maintenance must verify original ownership without enrolling a new
// directory or inventing a fresh lock file during inspection.
func AcquireExisting(path string) (func(), error) { return acquire(path, syscall.OPEN_EXISTING, true) }
func acquire(path string, creation uint32, existing bool) (func(), error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	flags := uint32(syscall.FILE_ATTRIBUTE_NORMAL)
	if existing {
		flags |= 0x00200000 /* FILE_FLAG_OPEN_REPARSE_POINT */
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, creation, flags, 0)
	if err != nil {
		if errors.Is(err, syscall.Errno(32)) {
			return nil, fmt.Errorf("%w: %w", ErrBusy, err)
		} // ERROR_SHARING_VIOLATION
		return nil, err
	}
	if existing {
		var info syscall.ByHandleFileInformation
		if err = syscall.GetFileInformationByHandle(h, &info); err != nil || info.FileAttributes&(syscall.FILE_ATTRIBUTE_DIRECTORY|0x400) != 0 || info.FileSizeHigh != 0 || info.FileSizeLow != 0 {
			syscall.CloseHandle(h)
			return nil, errors.New("original lock is not an empty regular file")
		}
	}
	var once sync.Once
	return func() { once.Do(func() { syscall.CloseHandle(h) }) }, nil
}
