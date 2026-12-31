//go:build windows

package localfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestProtectWindowsSetsUserOwnerAndInheritsUserOnlyAccessBeforeWrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private root")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// Elevated CI reproduces the group-owner case explicitly. Normal tokens
	// still exercise Protect and check real ownership instead of assuming it.
	if windows.GetCurrentProcessToken().IsElevated() {
		admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, admins, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := Protect(dir); err != nil {
		t.Fatal(err)
	}
	assertWindowsPrivateSecurity(t, dir, true, true)
	child := filepath.Join(dir, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(child, "receipt.json")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// Before any content, verify inheritance grants only the specific user;
	// the token's default owner is independent and may still be Administrators.
	assertWindowsPrivateSecurity(t, child, true, false)
	assertWindowsPrivateSecurity(t, path, false, false)
	for _, object := range []string{child, path} {
		if err := Protect(object); err != nil {
			t.Fatal(err)
		}
	}
	assertWindowsPrivateSecurity(t, child, true, true)
	assertWindowsPrivateSecurity(t, path, false, true)
	for _, content := range []string{"first confidential receipt", "replacement receipt"} {
		if err := WritePrivate(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
		assertWindowsPrivateSecurity(t, path, false, true)
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != content {
			t.Fatal("private replacement content", err)
		}
	}
}

func assertWindowsPrivateSecurity(t *testing.T, path string, directory, explicitlyProtected bool) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		t.Fatal("read private security descriptor", err)
	}
	if explicitlyProtected {
		owner, _, err := sd.Owner()
		if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
			t.Fatalf("private object owner is not current user: %s (%v)", path, err)
		}
	}
	control, _, err := sd.Control()
	if err != nil || (control&windows.SE_DACL_PROTECTED != 0) != explicitlyProtected {
		t.Fatalf("private DACL protection mismatch: %s (%v)", path, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		t.Fatalf("expected exactly one private user ACE: %s (%v)", path, err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(user.User.Sid) || ace.Mask != fileAllAccess || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
		t.Fatalf("private ACE is not current-user full access: %s", path)
	}
	if directory && ace.Header.AceFlags&(windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE) != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE {
		t.Fatalf("private directory ACE is not inheritable: %s", path)
	}
	if !explicitlyProtected && ace.Header.AceFlags&windows.INHERITED_ACE == 0 {
		t.Fatalf("new empty object's private ACE did not inherit: %s", path)
	}
}

func TestCheckPrivateRejectsUnprotectedWindowsCredential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential.json")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivate(path); err == nil {
		t.Fatal("unprotected credential accepted")
	}
	if err := Protect(path); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivate(path); err != nil {
		t.Fatal("protected credential refused", err)
	}
}

// Reproduce an ordinary user-owned file or folder on a secondary drive that
// grants Modify, with WRITE_OWNER explicitly denied. The owner can still
// tighten its DACL without requiring administrator privileges.
func TestProtectWindowsOwnedObjectWithoutWriteOwner(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range []bool{false, true} {
		name := "file"
		if directory {
			name = "directory"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "owned")
			if directory {
				err = os.Mkdir(path, 0700)
			} else {
				err = os.WriteFile(path, []byte("fixture"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := Protect(path); err != nil {
				t.Fatal(err)
			}
			sid := user.User.Sid.String()
			// Modify includes DELETE, read, write and execute, but not WRITE_OWNER.
			// The deny ACE makes the precondition explicit even in elevated CI.
			flags := ""
			if directory {
				flags = "OICI"
			}
			sd, err := windows.SecurityDescriptorFromString("D:P(D;;WO;;;" + sid + ")(A;" + flags + ";0x1301bf;;;" + sid + ")")
			if err != nil {
				t.Fatal(err)
			}
			dacl, _, err := sd.DACL()
			if err != nil {
				t.Fatal(err)
			}
			if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
				t.Fatal(err)
			}
			if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, user.User.Sid, nil, nil, nil); err == nil {
				t.Skip("test token can set ownership despite denied WRITE_OWNER")
			} else if err != windows.ERROR_ACCESS_DENIED {
				t.Fatalf("unexpected ownership operation error: %v", err)
			}
			if err := Protect(path); err != nil {
				t.Fatalf("user-owned object should need only WRITE_DAC: %v", err)
			}
			assertWindowsPrivateSecurity(t, path, directory, true)
		})
	}
}

func TestWindowsDrivePathForPrivateUpdates(t *testing.T) {
	long := `D:\` + strings.Repeat(`中文 long data directory 123456789\`, 9) + "runner.json"
	if got := win32Path(long); got != `\\?\`+long {
		t.Fatal("canonical drive path did not get extended form")
	}
	for _, path := range []string{
		`D:\short\runner.json`, long[3:], `\\?\` + long, `\\server\share\` + long[3:],
		long + ".", long + " ", long + `\..\runner.json`, long + `\NUL`,
	} {
		if win32Path(path) != path {
			t.Fatalf("changed drive or normalization semantics for %q", path)
		}
	}
}

func TestWindowsPrivateDirectoryRejectsVolumeRoots(t *testing.T) {
	// Exercise only path validation. Never call Protect on an actual root.
	for _, path := range []string{`D:\`, `C:\enrollment\..`, `\\?\D:\`, `\\server\share\`} {
		if err := checkPrivateDirectory(path); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("did not reject %s as a volume root: %v", path, err)
		}
	}
	if err := checkPrivateDirectory(`D:\Coordica\中心 数据`); err != nil {
		t.Fatal(err)
	}
}
