//go:build windows

package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type maintenanceFileID struct{ volume, high, low uint32 }

func maintenanceFileIdentity(h windows.Handle) (maintenanceFileID, error) {
	var info windows.ByHandleFileInformation
	if e := windows.GetFileInformationByHandle(h, &info); e != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return maintenanceFileID{}, errors.New("file identity is not verifiable")
	}
	return maintenanceFileID{info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow}, nil
}

func openMaintenanceImage(path string, content bool) (windows.Handle, maintenanceFileID, error) {
	ptr, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return 0, maintenanceFileID{}, e
	}
	access, sharing := uint32(windows.FILE_READ_ATTRIBUTES), uint32(windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
	if content {
		access, sharing = windows.GENERIC_READ, windows.FILE_SHARE_READ
	}
	h, e := windows.CreateFile(ptr, access, sharing, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return 0, maintenanceFileID{}, e
	}
	id, e := maintenanceFileIdentity(h)
	if e != nil {
		windows.CloseHandle(h)
		return 0, maintenanceFileID{}, e
	}
	if content && !matchingSupervisorHandle(h, path) {
		windows.CloseHandle(h)
		return 0, maintenanceFileID{}, errors.New("image path is not verifiable")
	}
	return h, id, nil
}

// Query image only, not command lines, for other processes; this also detects
// accessible hard-linked/renamed aliases of the original executable.
func maintenanceImagePath(pid uint32) (string, error) {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return "", e
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if e = windows.QueryFullProcessImageName(h, 0, &b[0], &n); e != nil || n == 0 {
		return "", errors.New("image path unavailable")
	}
	return windows.UTF16ToString(b[:n]), nil
}

func maintenanceSnapshot() ([]maintenanceProcess, error) {
	snapshot, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return nil, errors.New("cannot verify Windows process inventory")
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if e = windows.Process32First(snapshot, &entry); e != nil {
		return nil, errors.New("cannot read Windows process inventory")
	}
	var all []maintenanceProcess
	for {
		all = append(all, maintenanceProcess{entry.ProcessID, entry.ParentProcessID, windows.UTF16ToString(entry.ExeFile[:])})
		e = windows.Process32Next(snapshot, &entry)
		if errors.Is(e, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if e != nil {
			return nil, errors.New("incomplete Windows process inventory")
		}
	}
	return all, nil
}

// These additional Windows app bytes were built and signature-verified for
// official releases by the maintainer. Source and target manifest digests
// are always accepted as well. Unknown locally-built bytes cannot establish
// a pure MCP role from argv/build metadata alone.
var knownMaintenanceChatImages = []string{
	"72ca579c80d5c89bead2d2080466f1eec90a7c9090ec3b9c89ccf17dc0a34708", // P3.2
	"8d113af7b78a61fdb841ce1440c76b93e99178836d03679a4c67e43a756301e0", // P3.4
	"947841e18bca5501a80719723627efec9771c964b873830d485ee8e26afefdb7", // P3.8
	"63d5e23d65e760ac7c96a23daaf52d75da58268e545d40d35b07f03d13b0c3c2", // P3.9
	"a04f57450a6fa9e6756aa85db900bfa178980c3f69711f2f73107b828e1172e5", // P3.10
}

func trustedMaintenanceChatImage(h windows.Handle, hashes []string) bool {
	// Own the handle for the duration of the bounded content check.
	f := os.NewFile(uintptr(h), "maintenance image")
	if f == nil {
		windows.CloseHandle(h)
		return false
	}
	defer f.Close()
	hash := sha256.New()
	n, e := io.Copy(hash, io.LimitReader(f, maxArtifact+1))
	if e != nil || n <= 0 || n > maxArtifact {
		return false
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	for _, v := range hashes {
		if digest == v && digestRE.MatchString(v) {
			return true
		}
	}
	for _, v := range knownMaintenanceChatImages {
		if digest == v {
			return true
		}
	}
	return false
}

func verifiedSeparateChat(p maintenanceProcess, target, data, supervisorDir string, targetID, supervisorID maintenanceFileID, snapshotAt time.Time, hashes []string) MaintenanceProcessStatus {
	v := MaintenanceProcessStatus{PID: p.pid, Role: "unknown", Installation: "unknown", Reason: "process_identity_unverified"}
	h, image, args, e := targetedProcess(p.pid)
	if e != nil {
		return v
	}
	defer windows.CloseHandle(h)
	v.Role = maintenanceRole(args)
	if !strings.EqualFold(filepath.Base(image), p.name) {
		return v
	}
	var created, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exit, &kernel, &user) != nil || created.Nanoseconds() > snapshotAt.UnixNano() {
		return v
	}
	parent, e := runningParentOf(p.pid)
	if e != nil || parent != p.parent {
		return v
	}
	status, e := windows.WaitForSingleObject(h, 0)
	if e != nil || status != uint32(windows.WAIT_TIMEOUT) {
		return v
	}
	if ensureCanonicalExisting(image, false) != nil {
		return v
	}
	file, id, e := openMaintenanceImage(image, true)
	if e != nil {
		return v
	}
	if id == targetID || id == supervisorID || withinMaintenancePath(filepath.Dir(target), image) || withinMaintenancePath(data, image) || withinMaintenancePath(supervisorDir, image) {
		windows.CloseHandle(file)
		v.Installation = "same"
		v.Reason = "original_installation"
		return v
	}
	profile, ok := standaloneChatProfile(args)
	if !ok {
		windows.CloseHandle(file)
		v.Reason = "non_chat_or_ambiguous_role"
		return v
	}
	if withinMaintenancePath(data, profile) || withinMaintenancePath(filepath.Dir(target), profile) || withinMaintenancePath(supervisorDir, profile) {
		windows.CloseHandle(file)
		v.Installation = "same"
		v.Reason = "original_data_or_installation"
		return v
	}
	if ensureCanonicalExisting(profile, false) != nil {
		windows.CloseHandle(file)
		v.Reason = "profile_path_unverified"
		return v
	}
	// Do not read the private profile. Verify the resolved file identity/path,
	// and reject a hard-linked profile whose ownership is ambiguous.
	prof, _, e := openMaintenanceImage(profile, false)
	if e != nil {
		windows.CloseHandle(file)
		v.Reason = "profile_path_unverified"
		return v
	}
	var info windows.ByHandleFileInformation
	valid := windows.GetFileInformationByHandle(prof, &info) == nil && info.NumberOfLinks == 1 && verifiedSupervisorHandlePath(prof, profile)
	windows.CloseHandle(prof)
	if !valid {
		windows.CloseHandle(file)
		v.Reason = "profile_path_unverified"
		return v
	}
	if !trustedMaintenanceChatImage(file, hashes) {
		v.Reason = "chat_image_unverified"
		return v
	}
	// The actual process handle must still refer to the live snapshot subject.
	if status, e = windows.WaitForSingleObject(h, 0); e != nil || status != uint32(windows.WAIT_TIMEOUT) {
		return v
	}
	v.Installation = "separate"
	v.Reason = "independent_chat_profile"
	return v
}

func inspectMaintenanceInventory(target, data string, original *liveProcessProof, live bool, hashes []string) (maintenanceInventory, error) {
	var out maintenanceInventory
	if original == nil || original.childPID == 0 || original.parentPID == 0 || original.childPID == original.parentPID {
		return out, errors.New("original process proof missing")
	}
	// Check exact original process handles, not only the process IDs. Retain
	// both recorded IDs for every stopped-phase scan, including PID reuse.
	childState, childErr := windows.WaitForSingleObject(original.child, 0)
	parentState, parentErr := windows.WaitForSingleObject(original.parent, 0)
	expected := uint32(windows.WAIT_OBJECT_0)
	if live {
		expected = uint32(windows.WAIT_TIMEOUT)
	}
	if childErr != nil || parentErr != nil || childState != expected || parentState != expected {
		return out, errors.New("original process state cannot be verified")
	}
	snapshotAt := time.Now()
	all, e := maintenanceSnapshot()
	if e != nil {
		return out, e
	}
	targetHandle, targetID, e := openMaintenanceImage(target, true)
	if e != nil {
		return out, errors.New("original installation file identity unavailable")
	}
	defer windows.CloseHandle(targetHandle)
	var supervisorID maintenanceFileID
	if original.parentImage == nil {
		return out, errors.New("original supervisor image identity unavailable")
	}
	supervisorID, e = maintenanceFileIdentity(windows.Handle(original.parentImage.Fd()))
	if e != nil {
		return out, e
	}
	supervisorDir := filepath.Dir(original.parentPath)
	return classifyMaintenanceProcesses(all, original.childPID, original.parentPID, uint32(os.Getpid()), live, func(p maintenanceProcess) (MaintenanceProcessStatus, bool) {
		if !potentialMaintenanceName(p.name, filepath.Base(target)) {
			// Query only image identity in the accessible nonmatching cases; do not
			// inspect unrelated command lines. Unqueryable system processes are not
			// inferred to be related solely from lack of access.
			image, pathErr := maintenanceImagePath(p.pid)
			if pathErr != nil {
				return MaintenanceProcessStatus{}, false
			}
			related := withinMaintenancePath(filepath.Dir(target), image) || withinMaintenancePath(data, image) || withinMaintenancePath(supervisorDir, image)
			h, id, fileErr := openMaintenanceImage(image, false)
			if fileErr == nil {
				windows.CloseHandle(h)
				related = related || id == targetID || id == supervisorID
			}
			if !related {
				return MaintenanceProcessStatus{}, false
			}
			return MaintenanceProcessStatus{p.pid, "unknown", "same", "original_image_or_path_alias"}, true
		}
		return verifiedSeparateChat(p, target, data, supervisorDir, targetID, supervisorID, snapshotAt, hashes), true
	})
}
