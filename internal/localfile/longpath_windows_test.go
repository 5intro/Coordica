//go:build windows

package localfile

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLongExistingPathWindows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "中文 Long Snapshot Directory")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	check := func(input string) {
		t.Helper()
		got, err := LongExistingPath(input)
		if err != nil || !strings.HasSuffix(got, "中文 Long Snapshot Directory") {
			t.Fatal(got, err)
		}
		if err = os.WriteFile(filepath.Join(got, "sample.txt"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check(dir)
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetShortPathName(ptr, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Skip("volume does not offer DOS short path")
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, dir) {
		t.Skip("volume does not generate short aliases")
	}
	check(short)
}
