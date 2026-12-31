//go:build !windows

package localfile

import "path/filepath"

func LongExistingPath(path string) (string, error) { return filepath.Abs(path) }
