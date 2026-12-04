package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/store"
	"golang.org/x/sys/unix"
)

// Some runners mount the system temp directory under a different UID.
// Use a private directory in the checked-out workspace when the production
// ancestry check rejects that mount. Keep the same check in both cases.
func newDshRuntimeTestRoot(t *testing.T) string {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fd, err := openDshRuntimeDir(tmp)
	if err == nil {
		_ = unix.Close(fd)
		return tmp
	}

	working, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	working, err = filepath.EvalSymlinks(working)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(working, ".dsh-runtime-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	fd, err = openDshRuntimeDir(root)
	if err != nil {
		t.Fatalf("test workspace cannot host private DSH state: %v", err)
	}
	_ = unix.Close(fd)
	return root
}

func TestDshRuntimeHostManifest(t *testing.T) {
	root := newDshRuntimeTestRoot(t)
	file := filepath.Join(root, "dsh-host.json")
	const manifest = `{
		"version":1,"role":"local-dsh-loopback","model":"deepseek-test",
		"loopback_url":"http://127.0.0.1:9911/v1","executable":"/fixture/dsh","workspace":"/fixture/work"
	}`
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(manifest)
	host, digest, err := readDshRuntimeHost(root)
	if err != nil || host.Role != "local-dsh-loopback" || !isDshRuntimeHex(digest, 32) {
		t.Fatalf("host manifest failed validation: %v", err)
	}
	write("\n " + manifest + "\t")
	if _, formattedDigest, err := readDshRuntimeHost(root); err != nil || formattedDigest != digest {
		t.Fatalf("formatting changed the host digest: %v", err)
	}
	write(strings.Replace(manifest, "deepseek-test", "deepseek-changed", 1))
	if _, alteredDigest, err := readDshRuntimeHost(root); err != nil || alteredDigest == digest {
		t.Fatalf("different model did not change host digest: %v", err)
	}

	for _, test := range []struct{ name, raw string }{
		{"duplicate", `{"version":1,` + manifest[1:]},
		{"case alias", `{"Version":1,` + manifest[1:]},
		{"unknown field", `{"extra":"marker",` + manifest[1:]},
		{"relative executable", strings.Replace(manifest, "/fixture/dsh", "fixture/dsh", 1)},
		{"trailing record", manifest + "{}"},
		{"oversize", manifest + strings.Repeat(" ", dshHostFileLimit)},
	} {
		t.Run(test.name, func(t *testing.T) {
			write(test.raw)
			if _, _, err := readDshRuntimeHost(root); err == nil {
				t.Fatal("invalid host manifest was accepted")
			}
		})
	}
	write(manifest)
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readDshRuntimeHost(root); err == nil {
		t.Fatal("readable-by-others host manifest was accepted")
	}
}

func TestDshRuntimeRootLock(t *testing.T) {
	root := newDshRuntimeTestRoot(t)
	path := filepath.Join(root, "dsh-runtime.lock")
	unlock, err := lockDshRuntimeRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unlock)
	if second, err := lockDshRuntimeRoot(root); err == nil {
		second()
		t.Fatal("acquired the lock while another invocation held it")
	}
	unlock()
	if second, err := lockDshRuntimeRoot(root); err != nil {
		t.Fatal(err)
	} else {
		second()
	}
	other := newDshRuntimeTestRoot(t)
	alias := filepath.Join(other, "alias")
	if err := os.Symlink(filepath.Dir(root), alias); err != nil {
		t.Fatal(err)
	}
	unsafe := []string{filepath.Join(alias, filepath.Base(root)), root + "/.", root + "\x00suffix"}
	for _, name := range []string{"data?parameter=value", "data\nwith-control", "data\u0085with-control"} {
		dir := filepath.Join(other, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		unsafe = append(unsafe, dir)
	}
	for _, dir := range unsafe {
		if unlock, err := lockDshRuntimeRoot(dir); err == nil {
			unlock()
			t.Fatal("acquired a lock through an unsafe directory path")
		}
	}
	writableParent := filepath.Join(other, "writable")
	child := filepath.Join(writableParent, "private")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(writableParent, 0777); err != nil {
		t.Fatal(err)
	}
	if unlock, err := lockDshRuntimeRoot(child); err == nil {
		unlock()
		t.Fatal("acquired a lock below a writable non-sticky directory")
	}
	if err := os.Chmod(writableParent, 0777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if unlock, err := lockDshRuntimeRoot(child); err != nil {
		t.Fatalf("trusted sticky ancestor rejected: %v", err)
	} else {
		unlock()
	}
	if err := os.Link(path, filepath.Join(other, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if unlock, err := lockDshRuntimeRoot(root); err == nil {
		unlock()
		t.Fatal("acquired a hard-linked lock file")
	}
}

func TestDshRuntimeDBLiteralDataPath(t *testing.T) {
	root := filepath.Join(newDshRuntimeTestRoot(t), "data#fragment")
	state := filepath.Join(root, "dsh-runtime")
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockDshRuntimeRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	// Absolute paths passed through store.Open use # literally.
	db, err := store.Open(filepath.Join(state, "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkDshRuntimeDB(state); err != nil {
		t.Fatal(err)
	}
}

func TestDshRuntimeAccessAndDatabaseFiles(t *testing.T) {
	state := newDshRuntimeTestRoot(t)
	access := dshRuntimeAccess{
		BindingID: "session_" + strings.Repeat("a", 32), HostDigest: strings.Repeat("b", 64), Token: strings.Repeat("c", 64),
	}
	if err := writeDshRuntimeAccess(state, access); err != nil {
		t.Fatal(err)
	}
	if err := writeDshRuntimeAccess(state, access); err == nil {
		t.Fatal("overwrote the access record")
	}
	if read, err := readDshRuntimeAccess(state, access.HostDigest); err != nil || read != access {
		t.Fatalf("could not read original access record: %v", err)
	}
	if read, err := readDshRuntimeAccess(state, strings.Repeat("d", 64)); err == nil || read != (dshRuntimeAccess{}) {
		t.Fatal("returned access for a different manifest digest")
	}
	if err := checkDshRuntimeDB(state); err == nil {
		t.Fatal("accepted missing SQLite database")
	}
	db := filepath.Join(state, "runtime.db")
	if err := os.WriteFile(db, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkDshRuntimeDB(state); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		t.Run(suffix, func(t *testing.T) {
			if err := os.Symlink(db, db+suffix); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(db + suffix)
			if err := checkDshRuntimeDB(state); err == nil {
				t.Fatal("accepted linked SQLite sidecar")
			}
		})
	}
	if err := os.Chmod(db, 0660); err != nil {
		t.Fatal(err)
	}
	if err := checkDshRuntimeDB(state); err == nil {
		t.Fatal("accepted SQLite file with group access")
	}
	file := filepath.Join(state, "access.json")
	if err := os.Rename(file, file+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+".original", file); err != nil {
		t.Fatal(err)
	}
	if _, err := readDshRuntimeAccess(state, access.HostDigest); err == nil {
		t.Fatal("read a symlinked access record")
	}
}
