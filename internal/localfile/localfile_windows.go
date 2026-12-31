//go:build windows

package localfile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var kernel32 = syscall.NewLazyDLL("kernel32.dll")

// Windows does not support POSIX directory fsync. File replacement uses the
// write-through MoveFileExW path below; do not try FlushFileBuffers on a folder.
func syncDirectory(string) error { return nil }

// The raw ACL and move APIs do not get os.Open's extended-length
// conversion. Only prefix canonical, absolute drive paths. In particular
// never reinterpret a device path or a Win32-normalized trailing dot/space.
func win32Path(path string) string {
	if len(path) < 248 || !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || filepath.Clean(path) != path || !filepath.IsLocal(path[3:]) {
		return path
	}
	for part := range strings.SplitSeq(path[3:], `\`) {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return path
		}
	}
	return `\\?\` + path
}

// The ACL below is inheritable. A mistaken --data D:\ must not apply it
// to the entire drive, even when an elevated user could set it.
func checkPrivateDirectory(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if filepath.Dir(absolute) == absolute {
		return fmt.Errorf("refusing to change the ACL of a volume root: %w", os.ErrPermission)
	}
	return nil
}

// Protect sets the current process user as owner with a protected user-only
// DACL. Directory ACEs inherit that specific user SID, independent of an
// elevated token's default Administrators owner. Protect children explicitly
// before writing to set their ownership as well; ownership does not inherit.
func Protect(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("private file user: %w", err)
	}
	sid := user.User.Sid.String()
	sddl := "D:P(A;;FA;;;" + sid + ")"
	if info.IsDir() {
		if err := checkPrivateDirectory(path); err != nil {
			return err
		}
		sddl = "D:P(A;OICI;FA;;;" + sid + ")"
	}
	descriptor, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return fmt.Errorf("private security descriptor: %w", err)
	}
	// A user-owned object can allow WRITE_DAC without WRITE_OWNER (for
	// example when a non-system volume grants Modify rather than Full Control).
	// Asking to set the same owner again unnecessarily demands WRITE_OWNER.
	current, err := windows.GetNamedSecurityInfo(win32Path(path), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read private file owner: %w", err)
	}
	owner, _, err := current.Owner()
	if err != nil || owner == nil {
		return fmt.Errorf("private file owner unavailable: %w", os.ErrPermission)
	}
	security := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	var ownerToSet *windows.SID
	if !owner.Equals(user.User.Sid) {
		// Preserve the existing group-owner handling: set both together when
		// ownership really differs. Never enable privileges or accept a foreign owner.
		security |= windows.OWNER_SECURITY_INFORMATION
		ownerToSet = user.User.Sid
	}
	if err := windows.SetNamedSecurityInfo(win32Path(path), windows.SE_FILE_OBJECT, security, ownerToSet, nil, dacl, nil); err != nil {
		return fmt.Errorf("private file owner and ACL: %w", err)
	}
	return nil
}

// Replace replaces an existing destination without an unlink window and asks
// Windows to flush the move before returning.
func Replace(source, dest string) error {
	from, err := syscall.UTF16PtrFromString(win32Path(source))
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(win32Path(dest))
	if err != nil {
		return err
	}
	ok, _, err := kernel32.NewProc("MoveFileExW").Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), 0x1|0x8)
	if ok == 0 {
		return fmt.Errorf("replace persisted file: %w", err)
	}
	return nil
}

// CheckPrivate validates the same user-only protected DACL as Protect. POSIX
// mode bits on Windows do not describe who can read a credential file.
func CheckPrivate(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return os.ErrPermission
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(win32Path(path), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return os.ErrPermission
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return os.ErrPermission
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		return os.ErrPermission
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err = windows.GetAce(dacl, 0, &ace); err != nil {
		return err
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	const allAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(user.User.Sid) || ace.Mask != allAccess || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
		return os.ErrPermission
	}
	return nil
}
