//go:build windows

package selfupdate

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type liveProcessProof struct {
	child, parent       windows.Handle
	childPID, parentPID uint32
	parentImage         *os.File
	parentPath          string
	supervisor          LegacySupervisor
	supervisorBinding   string
}

func (p *liveProcessProof) close() {
	if p.parentImage != nil {
		p.parentImage.Close()
		p.parentImage = nil
	}
	if p.child != 0 {
		windows.CloseHandle(p.child)
		p.child = 0
	}
	if p.parent != 0 {
		windows.CloseHandle(p.parent)
		p.parent = 0
	}
}

func targetedProcess(pid uint32) (windows.Handle, string, []string, error) {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if e != nil {
		return 0, "", nil, errors.New("cannot open exact original process")
	}
	fail := func() (windows.Handle, string, []string, error) {
		windows.CloseHandle(h)
		return 0, "", nil, errors.New("cannot verify exact original process image and command")
	}
	image := make([]uint16, 32768)
	size := uint32(len(image))
	if e = windows.QueryFullProcessImageName(h, 0, &image[0], &size); e != nil || size == 0 {
		return fail()
	}
	var required uint32
	e = windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, nil, 0, &required)
	if required < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) || required > 131072 {
		return fail()
	}
	buf := make([]byte, required)
	if e = windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &required); e != nil {
		return fail()
	}
	u := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
	base := uintptr(unsafe.Pointer(&buf[0]))
	ptr := uintptr(unsafe.Pointer(u.Buffer))
	if u.Length == 0 || u.Length%2 != 0 || ptr < base || ptr-base > uintptr(len(buf)) || uintptr(u.Length) > uintptr(len(buf))-(ptr-base) {
		return fail()
	}
	raw := unsafe.Slice(u.Buffer, int(u.Length)/2)
	argv, e := windows.DecomposeCommandLine(windows.UTF16ToString(raw))
	if e != nil || len(argv) == 0 {
		return fail()
	}
	return h, windows.UTF16ToString(image[:size]), argv, nil
}

func runningParentOf(pid uint32) (uint32, error) {
	snap, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return 0, e
	}
	defer windows.CloseHandle(snap)
	var v windows.ProcessEntry32
	v.Size = uint32(unsafe.Sizeof(v))
	for e = windows.Process32First(snap, &v); e == nil; e = windows.Process32Next(snap, &v) {
		if v.ProcessID == pid && v.ParentProcessID != 0 {
			return v.ParentProcessID, nil
		}
	}
	return 0, errors.New("cannot verify original process parent")
}

// Validate the exact handle obtained without following a final-component
// reparse point, including its resolved full path (ancestor junctions).
func verifiedSupervisorHandlePath(h windows.Handle, image string) bool {
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return false
	}
	path := make([]uint16, 32768)
	n, e := windows.GetFinalPathNameByHandle(h, &path[0], uint32(len(path)), 0)
	if e != nil || n == 0 || n >= uint32(len(path)) {
		return false
	}
	resolved := windows.UTF16ToString(path[:n])
	// This entry is for dedicated local drive installations, not shares.
	if !strings.HasPrefix(resolved, "\\\\?\\") || strings.HasPrefix(strings.ToUpper(resolved), "\\\\?\\UNC\\") {
		return false
	}
	resolved = strings.TrimPrefix(resolved, "\\\\?\\")
	return strings.EqualFold(filepath.Clean(resolved), image) && ensureCanonicalExisting(image, false) == nil
}

// Resolve and compare the path with two handles that both retain read-only
// sharing. os.Stat/os.SameFile may lazily reopen a Windows file with no
// sharing, which conflicts with our held handle. Handle IDs avoid that
// implicit reopen and still prevent writes/deletes through the entire proof.
func matchingSupervisorHandle(h windows.Handle, image string) bool {
	if !verifiedSupervisorHandlePath(h, image) {
		return false
	}
	ptr, e := windows.UTF16PtrFromString(image)
	if e != nil {
		return false
	}
	second, e := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return false
	}
	defer windows.CloseHandle(second)
	if !verifiedSupervisorHandlePath(second, image) {
		return false
	}
	var a, b windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &a) != nil || windows.GetFileInformationByHandle(second, &b) != nil {
		return false
	}
	return a.VolumeSerialNumber == b.VolumeSerialNumber && a.FileIndexHigh == b.FileIndexHigh && a.FileIndexLow == b.FileIndexLow
}

func verifyLiveProcesses(target, data string, args []string, receipt childReceipt) (p *liveProcessProof, err error) {
	p = &liveProcessProof{childPID: uint32(receipt.PID)}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	var image string
	var argv []string
	p.child, image, argv, err = targetedProcess(p.childPID)
	if err != nil || !strings.EqualFold(filepath.Clean(image), target) {
		return p, launchError("legacy_child_identity_unverified")
	}
	if !slices.Equal(argv[1:], args) {
		return p, launchError("legacy_supervisor_arguments_mismatch")
	}
	p.parentPID, err = runningParentOf(p.childPID)
	if err != nil {
		return p, launchError("legacy_parent_identity_unverified")
	}
	p.parent, image, argv, err = targetedProcess(p.parentPID)
	if err != nil || !strings.EqualFold(filepath.Base(image), "coordica-updater.exe") {
		return p, launchError("legacy_parent_identity_unverified")
	}
	var childCreated, parentCreated, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(p.child, &childCreated, &exit, &kernel, &user) != nil || windows.GetProcessTimes(p.parent, &parentCreated, &exit, &kernel, &user) != nil || parentCreated.Nanoseconds() > childCreated.Nanoseconds() {
		return p, launchError("legacy_parent_identity_unverified")
	}
	// Separate directories are legal only with a verified original regular
	// image outside mutable data and a trusted byte-for-byte supervisor.
	if ensureCanonicalExisting(image, false) != nil || strings.EqualFold(image, target) {
		return p, launchError("legacy_supervisor_path_unverified")
	}
	if rel, e := filepath.Rel(data, image); e == nil && filepath.IsLocal(rel) {
		return p, launchError("legacy_supervisor_path_unverified")
	}
	ptr, e := windows.UTF16PtrFromString(image)
	if e != nil {
		return p, launchError("legacy_supervisor_path_unverified")
	}
	// Hold a share-read-only handle across validation, confirmation and
	// graceful stop; no replacement/deletion/write of the attested image.
	h, e := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return p, launchError("legacy_supervisor_path_unverified")
	}
	p.parentPath = image
	p.parentImage = os.NewFile(uintptr(h), "original supervisor")
	if p.parentImage == nil {
		windows.CloseHandle(h)
		return p, launchError("legacy_supervisor_path_unverified")
	}
	if !matchingSupervisorHandle(h, image) {
		return p, launchError("legacy_supervisor_path_unverified")
	}
	layout := "separate_directory"
	if strings.EqualFold(filepath.Dir(image), filepath.Dir(target)) {
		layout = "same_directory"
	}
	p.supervisor = LegacySupervisor{Trust: "unverified", Layout: layout}
	recipe, e := verifyOriginalSupervisorBuild(p.parentImage, receipt.Build)
	if e != nil {
		return p, e
	}
	p.supervisor.Commit = recipe.commit
	p.supervisor.Trust = "reproduced_sha256"
	if len(args) < 3 || !verifyParentArgs(argv[1:], target, data, args[3:]) {
		return p, launchError("legacy_supervisor_arguments_mismatch")
	}
	if state, e := windows.WaitForSingleObject(p.child, 0); e != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return p, launchError("legacy_process_not_live")
	}
	if state, e := windows.WaitForSingleObject(p.parent, 0); e != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return p, launchError("legacy_process_not_live")
	}
	// The private confirmation digest also binds actual parent identity, bytes,
	// canonical path, creation times and full observed argument list.
	p.supervisorBinding = supervisorConfirmationBinding(image, recipe.sha, p.parentPID, parentCreated.Nanoseconds(), childCreated.Nanoseconds(), argv)
	return p, nil
}

func (p *liveProcessProof) waitStopped(ctx context.Context) error {
	d := time.NewTicker(250 * time.Millisecond)
	defer d.Stop()
	for {
		child, e := windows.WaitForSingleObject(p.child, 0)
		if e != nil {
			return e
		}
		parent, e := windows.WaitForSingleObject(p.parent, 0)
		if e != nil {
			return e
		}
		if child == windows.WAIT_OBJECT_0 && parent == windows.WAIT_OBJECT_0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("original processes did not both stop normally within maintenance window")
		case <-d.C:
		}
	}
}

// Verify the established connection itself before sending the Owner credential,
// not merely a listener which can disappear/rebind. IPv4 loopback only.
func exactLiveConnection(conn net.Conn, pid uint32) error {
	local, lok := conn.LocalAddr().(*net.TCPAddr)
	remote, rok := conn.RemoteAddr().(*net.TCPAddr)
	if !lok || !rok || local.IP.To4() == nil || remote.IP.To4() == nil || !local.IP.IsLoopback() || !remote.IP.IsLoopback() {
		return errors.New("maintenance requires IPv4 loopback")
	}
	proc := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	var n uint32
	_, _, _ = proc.Call(0, uintptr(unsafe.Pointer(&n)), 0, 2, 5, 0)
	if n < 4 || n > 16<<20 {
		return errors.New("cannot verify local established TCP ownership")
	}
	b := make([]byte, n)
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)), 0, 2, 5, 0)
	if r != 0 || n < 4 || n > uint32(len(b)) {
		return errors.New("cannot read local established TCP ownership")
	}
	count := binary.LittleEndian.Uint32(b[:4])
	if uint64(count)*24+4 > uint64(n) {
		return errors.New("invalid local TCP table")
	}
	for i := uint32(0); i < count; i++ {
		v := b[4+i*24 : 4+(i+1)*24]
		if binary.LittleEndian.Uint32(v[:4]) == 5 && binary.LittleEndian.Uint32(v[20:24]) == pid && net.IP(v[4:8]).Equal(remote.IP) && net.IP(v[12:16]).Equal(local.IP) && int(binary.BigEndian.Uint16(v[8:10])) == remote.Port && int(binary.BigEndian.Uint16(v[16:18])) == local.Port {
			return nil
		}
	}
	return errors.New("connection is not owned by the exact original Center process")
}
