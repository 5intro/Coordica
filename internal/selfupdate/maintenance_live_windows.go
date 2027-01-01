//go:build windows

package selfupdate

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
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
}

func (p *liveProcessProof) close() {
	if p.child != 0 {
		windows.CloseHandle(p.child)
	}
	if p.parent != 0 {
		windows.CloseHandle(p.parent)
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
	if err != nil {
		return p, err
	}
	if !strings.EqualFold(filepath.Clean(image), target) || !slices.Equal(argv[1:], args) {
		return p, errors.New("original process image or actual launch arguments differ")
	}
	p.parentPID, err = runningParentOf(p.childPID)
	if err != nil {
		return p, err
	}
	p.parent, image, argv, err = targetedProcess(p.parentPID)
	if err != nil {
		return p, err
	}
	// Restrict to the known original dedicated supervisor launch structure.
	if !strings.EqualFold(filepath.Dir(image), filepath.Dir(target)) || !strings.EqualFold(filepath.Base(image), "coordica-updater.exe") {
		return p, errors.New("original dedicated supervisor image differs")
	}
	if !verifyOriginalSupervisorBuild(image, receipt.Build) || !verifyParentArgs(argv[1:], target, data, args[3:]) {
		return p, errors.New("actual original supervisor configuration differs")
	}
	if state, e := windows.WaitForSingleObject(p.child, 0); e != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return p, errors.New("original child not still running")
	}
	if state, e := windows.WaitForSingleObject(p.parent, 0); e != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return p, errors.New("original supervisor not still running")
	}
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
