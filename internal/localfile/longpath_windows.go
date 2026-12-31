//go:build windows

package localfile

import (
	"fmt"
	"golang.org/x/sys/windows"
	"path/filepath"
)

// LongExistingPath expands DOS 8.3 aliases without changing access rules.
// The caller owns the existing object; expansion never grants permissions.
func LongExistingPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	ptr, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetLongPathName(ptr, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return "", fmt.Errorf("cannot resolve Windows long snapshot path")
	}
	return windows.UTF16ToString(buf[:n]), nil
}
