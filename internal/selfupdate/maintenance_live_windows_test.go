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
