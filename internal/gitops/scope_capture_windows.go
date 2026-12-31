//go:build windows

package gitops

import (
	"golang.org/x/sys/windows"
	"os"
)

func singleScopeLink(f *os.File, _ os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil {
		return false
	}
	return info.NumberOfLinks == 1 && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}
