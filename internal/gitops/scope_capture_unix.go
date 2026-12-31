//go:build !windows

package gitops

import (
	"os"
	"syscall"
)

func singleScopeLink(_ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
