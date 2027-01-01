//go:build windows

package selfupdate

import (
	"golang.org/x/sys/windows"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaintenanceActualWindowsProcessImageArgumentsAndConnectionOwnership(t *testing.T) {
	h, image, argv, e := targetedProcess(uint32(os.Getpid()))
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(h)
	actual, e := os.Executable()
	if e != nil || !strings.EqualFold(filepath.Clean(actual), filepath.Clean(image)) || len(argv) < 1 {
		t.Fatal("actual image/argv not verified")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	c, e := net.Dial("tcp4", l.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	server, e := l.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	if e = exactLiveConnection(c, uint32(os.Getpid())); e != nil {
		t.Fatal(e)
	}
	if e = exactLiveConnection(c, 0); e == nil {
		t.Fatal("wrong process accepted")
	}
}

func TestMaintenanceSupervisorHandleCanonicalIdentity(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "coordica-updater.exe")
	if err := os.WriteFile(name, []byte("synthetic path fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(name)
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(canonical)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if !matchingSupervisorHandle(h, canonical) || matchingSupervisorHandle(h, filepath.Join(filepath.Dir(canonical), "other.exe")) {
		t.Fatal("handle path identity not bound")
	}
	// The original handle is still held; a second read is permitted, but a
	// write or delete open must remain blocked.
	for _, access := range []uint32{windows.GENERIC_WRITE, windows.DELETE} {
		x, e := windows.CreateFile(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if e == nil {
			windows.CloseHandle(x)
			t.Fatalf("write/delete open allowed while proof held: %d", access)
		}
	}
	alias := filepath.Join(dir, "alias.exe")
	if err = os.Symlink(canonical, alias); err != nil {
		t.Log("symlink creation unavailable for ordinary test account; direct identity checks passed")
		return
	}
	aliasPath, err := windows.UTF16PtrFromString(alias)
	if err != nil {
		t.Fatal(err)
	}
	link, err := windows.CreateFile(aliasPath, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return
	} // OS refused the unsafe open itself.
	defer windows.CloseHandle(link)
	if verifiedSupervisorHandlePath(link, alias) {
		t.Fatal("reparse point accepted")
	}
}
