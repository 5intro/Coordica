package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"coordica/internal/jsoninput"
	"coordica/internal/localfile"
	"golang.org/x/sys/unix"
)

const (
	dshHostFileLimit   = 16 * 1024
	dshAccessFileLimit = 1024
)

type dshRuntimeHost struct {
	Version     int    `json:"version"`
	Role        string `json:"role"`
	Executable  string `json:"executable"`
	Workspace   string `json:"workspace"`
	Model       string `json:"model"`
	LoopbackURL string `json:"loopback_url"`
}

type dshRuntimeAccess struct {
	BindingID  string `json:"binding_id"`
	HostDigest string `json:"host_digest"`
	Token      string `json:"token"`
}

func readDshRuntimeHost(root string) (dshRuntimeHost, string, error) {
	const name = "dsh-host.json"
	dir, err := openDshRuntimeDir(root)
	if err != nil {
		return dshRuntimeHost{}, "", err
	}
	defer unix.Close(dir)
	raw, err := readDshRuntimePrivate(dir, name, dshHostFileLimit)
	var host dshRuntimeHost
	if err != nil || !decodeDshRuntimeJSON(raw, &host, dshHostFileLimit,
		"version", "role", "executable", "workspace", "model", "loopback_url") ||
		host.Version != 1 || host.Role != "local-dsh-loopback" ||
		!validDshHostPath(host.Executable) || !validDshHostPath(host.Workspace) ||
		!validDshHostValue(host.Model) || !validDshHostValue(host.LoopbackURL) {
		return dshRuntimeHost{}, "", errors.New("invalid or inaccessible dsh-host.json")
	}
	// The digest binds the manifest values, independent of JSON formatting.
	canonical, err := json.Marshal(host)
	if err != nil {
		return dshRuntimeHost{}, "", errors.New("could not encode dsh host configuration")
	}
	sum := sha256.Sum256(canonical)
	return host, hex.EncodeToString(sum[:]), nil
}

func validDshHostPath(s string) bool {
	return len(s) <= 4096 && filepath.IsAbs(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

func validDshHostValue(s string) bool {
	return s != "" && len(s) <= 128 &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func lockDshRuntimeRoot(root string) (func(), error) {
	dir, err := openDshRuntimeDir(root)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	const name = "dsh-runtime.lock"
	fd, err := unix.Openat(dir, name, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, errors.New("could not open private dsh runtime lock")
	}
	file := os.NewFile(uintptr(fd), name)
	if !dshRuntimePrivateFD(fd) {
		file.Close()
		return nil, errors.New("invalid dsh runtime lock file")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.New("dsh runtime is already in use")
		}
		return nil, errors.New("could not acquire dsh runtime lock")
	}
	var opened, named unix.Stat_t
	if unix.Fstat(fd, &opened) != nil ||
		unix.Fstatat(dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		!dshRuntimePrivateFile(named) || named.Dev != opened.Dev || named.Ino != opened.Ino {
		file.Close()
		return nil, errors.New("dsh runtime lock changed while acquiring it")
	}
	return func() { file.Close() }, nil
}

func readDshRuntimeAccess(state, digest string) (dshRuntimeAccess, error) {
	dir, err := openDshRuntimeDir(state)
	if err != nil {
		return dshRuntimeAccess{}, err
	}
	defer unix.Close(dir)
	raw, err := readDshRuntimePrivate(dir, "access.json", dshAccessFileLimit)
	var access dshRuntimeAccess
	if err != nil || !decodeDshRuntimeJSON(raw, &access, dshAccessFileLimit, "binding_id", "host_digest", "token") ||
		!validDshRuntimeAccess(access) {
		return dshRuntimeAccess{}, errors.New("invalid or inaccessible dsh runtime access record")
	}
	if access.HostDigest != digest {
		return dshRuntimeAccess{}, errors.New("dsh host configuration differs from the recorded configuration")
	}
	return access, nil
}

func decodeDshRuntimeJSON(raw []byte, dest any, max int, required ...string) bool {
	if !utf8.Valid(raw) || jsoninput.Decode(raw, dest, max) != nil {
		return false
	}
	// encoding/json accepts case-insensitive aliases for struct field tags.
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != len(required) {
		return false
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return false
		}
	}
	return true
}

func writeDshRuntimeAccess(state string, access dshRuntimeAccess) error {
	if !validDshRuntimeAccess(access) {
		return errors.New("invalid dsh runtime access record")
	}
	dir, err := openDshRuntimeDir(state)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	const name = "access.json"
	var stat unix.Stat_t
	if err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return errors.New("dsh runtime access record must be absent before creation")
	}
	raw, err := json.Marshal(access)
	if err != nil || localfile.WritePrivate(filepath.Join(state, name), raw) != nil {
		return errors.New("could not persist dsh runtime access record")
	}
	return nil
}

func validDshRuntimeAccess(a dshRuntimeAccess) bool {
	id, ok := strings.CutPrefix(a.BindingID, "session_")
	return ok && isDshRuntimeHex(id, 16) && isDshRuntimeHex(a.HostDigest, sha256.Size) && isDshRuntimeHex(a.Token, 32)
}

func isDshRuntimeHex(s string, size int) bool {
	if len(s) != hex.EncodedLen(size) {
		return false
	}
	for _, ch := range s {
		if !(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func checkDshRuntimeDB(state string) error {
	dir, err := openDshRuntimeDir(state)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	for _, name := range []string{"runtime.db", "runtime.db-wal", "runtime.db-shm", "runtime.db-journal"} {
		var stat unix.Stat_t
		err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if name != "runtime.db" && errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil || !dshRuntimePrivateFile(stat) {
			return errors.New("dsh runtime database and its sidecars must be private regular files")
		}
	}
	return nil
}

// Walk from / using directory descriptors. Require trusted ancestors because
// SQLite and durable file installation later reopen the validated path by name.
func openDshRuntimeDir(path string) (int, error) {
	invalid := errors.New("dsh runtime directory must be canonical and private with trusted ancestors")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return -1, invalid
	}
	// SQLite's driver treats ? as a DSN separator even outside file: URIs.
	// Embedded NULs also truncate the name at the SQLite C string boundary.
	if strings.ContainsRune(path, '?') || strings.ContainsFunc(path, unicode.IsControl) {
		return -1, errors.New("dsh runtime directory name cannot contain '?' or control characters")
	}
	const flags = unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return -1, invalid
	}
	for i, component := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		// The root mount is implicit in the host trust boundary. Its owner
		// may be unmapped in the calling user namespace.
		if !dshRuntimeTrustedAncestor(fd, i == 0) {
			unix.Close(fd)
			return -1, invalid
		}
		next, err := unix.Openat(fd, component, flags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, invalid
		}
		fd = next
	}
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != uint32(os.Geteuid()) || stat.Mode != unix.S_IFDIR|0700 {
		unix.Close(fd)
		return -1, invalid
	}
	return fd, nil
}

func dshRuntimeTrustedAncestor(fd int, mountRoot bool) bool {
	var stat unix.Stat_t
	return unix.Fstat(fd, &stat) == nil &&
		(mountRoot || stat.Uid == 0 || stat.Uid == uint32(os.Geteuid())) &&
		(stat.Mode&0022 == 0 || stat.Mode&unix.S_ISVTX != 0)
}

func readDshRuntimePrivate(dir int, name string, max int) ([]byte, error) {
	invalid := errors.New("dsh runtime file must be a private regular file of the expected size")
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, invalid
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if !dshRuntimePrivateFD(fd) {
		return nil, invalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(max)+1))
	if err != nil || len(raw) > max {
		return nil, invalid
	}
	return raw, nil
}

func dshRuntimePrivateFD(fd int) bool {
	var stat unix.Stat_t
	return unix.Fstat(fd, &stat) == nil && dshRuntimePrivateFile(stat)
}

func dshRuntimePrivateFile(stat unix.Stat_t) bool {
	return stat.Mode == unix.S_IFREG|0600 && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1
}
