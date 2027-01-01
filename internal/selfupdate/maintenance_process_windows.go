//go:build windows

package selfupdate

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"unsafe"
)

type maintenanceProcess struct {
	pid, parent uint32
	name        string
}

func stoppedProcessInventory(target string, oldPIDs []int) error {
	snapshot, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return errors.New("cannot verify Windows process inventory")
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if e = windows.Process32First(snapshot, &entry); e != nil {
		return errors.New("cannot read Windows process inventory")
	}
	var all []maintenanceProcess
	for {
		all = append(all, maintenanceProcess{entry.ProcessID, entry.ParentProcessID, windows.UTF16ToString(entry.ExeFile[:])})
		e = windows.Process32Next(snapshot, &entry)
		if errors.Is(e, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if e != nil {
			return errors.New("incomplete Windows process inventory")
		}
	}
	return verifyMaintenanceProcesses(all, filepath.Base(target), uint32(os.Getpid()), oldPIDs)
}
