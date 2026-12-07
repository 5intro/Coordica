package runtimedsh

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"coordica/internal/localfile"
	"coordica/internal/runtime"
)

const (
	harness          = "dsh"
	provider         = "deepseek-official"
	mockKey          = "mock-key"
	markerName       = "coordica-dsh-storage-id"
	maxExecutable    = 256 << 20
	launchPolicyID   = "coordica-dsh-acp-v1-loopback-1"
	launchSearchPath = "/usr/bin:/bin"
)

// LocalConfig selects a trusted executable and dedicated test paths. The
// external host is responsible for enforcing process and network isolation.
type LocalConfig struct {
	Executable, Workspace, StateRoot, LoopbackURL string
	BeforeResume                                  func(context.Context) error
	BeforePrompt                                  func(context.Context, runtime.Binding) error
}

type pathIdentity struct {
	Path          string
	Device, Inode uint64
}

type executableIdentity struct {
	File pathIdentity
	Hash string
}

type storageIdentity struct {
	Root, Sessions pathIdentity
	Marker         string
}

type launchConfig struct {
	storage    storageIdentity
	workspace  pathIdentity
	executable executableIdentity
	loopback   string
	patchPath  string
	patch      []byte
}

func prepareLaunch(config runtime.BindingConfig, native LocalConfig) (launchConfig, runtime.BindingConfig, error) {
	var launch launchConfig
	existing := config.ResumeScope != (runtime.BindingResumeScope{})
	if config.Target.Harness != harness || config.ProtocolVersion != "acp-v1" || config.ApprovalPolicy != "deny" ||
		config.Sandbox != "external" || config.Target.Effort != "" || !validModel(config.Target.Model) || !validLoopback(native.LoopbackURL) {
		return launch, config, runtime.ErrInvalid
	}
	root, err := canonicalDirectory(native.StateRoot, true)
	if err != nil {
		return launch, config, err
	}
	workspace, err := canonicalDirectory(native.Workspace, false)
	if err != nil || workspace == root || !cleanWorkspace(workspace.Path) {
		return launch, config, runtime.ErrInvalid
	}
	workspaceFingerprint := fingerprint(workspace)
	if config.WorkspaceFingerprint != "" && config.WorkspaceFingerprint != workspaceFingerprint {
		return launch, config, runtime.ErrConflict
	}
	config.WorkspaceFingerprint = workspaceFingerprint
	launch.workspace = workspace
	executablePath, err := canonicalPath(native.Executable)
	if err != nil {
		return launch, config, err
	}
	launch.executable, err = measureExecutable(executablePath)
	if err != nil {
		return launch, config, err
	}
	sessionPath := filepath.Join(root.Path, "sessions")
	if !existing {
		if err := localfile.MkdirAllDurable(sessionPath, 0700); err != nil {
			return launch, config, err
		}
	}
	sessions, err := directoryIdentity(sessionPath, true)
	if err != nil {
		return launch, config, errors.Join(runtime.ErrConflict, err)
	}
	marker, err := storageMarker(root.Path, !existing)
	if err != nil {
		return launch, config, err
	}
	launch.storage = storageIdentity{Root: root, Sessions: sessions, Marker: marker}
	launch.loopback = native.LoopbackURL
	launch.patch = launchPatch(native.LoopbackURL, config.Target.Model)
	patchHash := sha256.Sum256(launch.patch)
	launch.patchPath = filepath.Join(root.Path, fmt.Sprintf("acp-%x.yml", patchHash))
	if !existing {
		if err := installPrivateFile(launch.patchPath, launch.patch); err != nil {
			return launch, config, err
		}
		// A concurrent constructor may see the files before the original
		// writer syncs the directory. Make those entries durable here too.
		rootFile, err := os.Open(root.Path)
		if err != nil {
			return launch, config, err
		}
		if err := errors.Join(rootFile.Sync(), rootFile.Close()); err != nil {
			return launch, config, err
		}
	}
	if err := launch.verify(); err != nil {
		return launch, config, err
	}
	// Two workspaces using the same physical storage must contend on one
	// native ID. Workspace identity authorizes a resume, not a second writer.
	storageID := fingerprint(struct {
		RootDevice, RootInode, SessionsDevice, SessionsInode uint64
		Marker                                               string
	}{root.Device, root.Inode, sessions.Device, sessions.Inode, marker})
	supplied := config.ResumeScope
	config.ResumeScope = runtime.BindingResumeScope{}
	authorityID := fingerprint(struct {
		Policy, URL, Key, Path string
		Exe                    executableIdentity
		Patch                  [sha256.Size]byte
		Binding                runtime.BindingConfig
	}{launchPolicyID, launch.loopback, mockKey, launchSearchPath, launch.executable, patchHash, config})
	config.ResumeScope = runtime.BindingResumeScope{StorageID: storageID, AuthorityID: authorityID}
	if supplied != (runtime.BindingResumeScope{}) && supplied != config.ResumeScope {
		return launch, config, runtime.ErrConflict
	}
	return launch, config, nil
}

func (c launchConfig) verify() error {
	for _, expected := range []pathIdentity{c.storage.Root, c.storage.Sessions} {
		actual, err := directoryIdentity(expected.Path, true)
		if err != nil || actual != expected {
			return runtime.ErrConflict
		}
	}
	workspace, err := directoryIdentity(c.workspace.Path, false)
	if err != nil || workspace != c.workspace || !cleanWorkspace(c.workspace.Path) {
		return runtime.ErrConflict
	}
	marker, err := readPrivateFile(filepath.Join(c.storage.Root.Path, markerName), 64)
	if err != nil || string(marker) != c.storage.Marker {
		return runtime.ErrConflict
	}
	patch, err := readPrivateFile(c.patchPath, int64(len(c.patch)))
	if err != nil || !bytes.Equal(patch, c.patch) {
		return runtime.ErrConflict
	}
	executable, err := measureExecutable(c.executable.File.Path)
	if err != nil || executable != c.executable {
		return runtime.ErrConflict
	}
	return nil
}

func launchPatch(loopback, model string) []byte {
	return []byte(fmt.Sprintf(`- id: session-persistence-jsonl
  name: '@deepseek-ai/dsh-session-persistence-jsonl'
  config:
    root: !!js process.env.DSH_CONFORMANCE_PERSISTENCE_ROOT
    compression: none
- id: llm-deepseek
  name: '@deepseek-ai/dsh-llm-deepseek-api-key'
  config:
    baseURL: %q
- id: acp
  name: '@deepseek-ai/dsh-acp'
  config:
    provider: %q
    model: %q
`, loopback, provider, model))
}

func validLoopback(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() != "127.0.0.1" {
		return false
	}
	port, err := strconv.ParseUint(parsed.Port(), 10, 16)
	return err == nil && port != 0 && raw == fmt.Sprintf("http://127.0.0.1:%d/v1", port)
}

func validModel(model string) bool {
	return len(model) > 0 && len(model) <= 128 && !strings.ContainsFunc(model, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '.' && r != '_'
	})
}

// The pinned dsh CLI reads a project .env from its invoking directory.
func cleanWorkspace(path string) bool {
	_, err := os.Lstat(filepath.Join(path, ".env"))
	return errors.Is(err, os.ErrNotExist)
}

func canonicalPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", runtime.ErrInvalid
	}
	return filepath.EvalSymlinks(path)
}

func canonicalDirectory(path string, private bool) (pathIdentity, error) {
	path, err := canonicalPath(path)
	if err != nil {
		return pathIdentity{}, err
	}
	return directoryIdentity(path, private)
}

func directoryIdentity(path string, private bool) (pathIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return pathIdentity{}, err
	}
	if !info.IsDir() || private && !ownedPrivate(info, 0700) {
		return pathIdentity{}, runtime.ErrInvalid
	}
	return identityOf(path, info), nil
}

func identityOf(path string, info os.FileInfo) pathIdentity {
	stat := info.Sys().(*syscall.Stat_t)
	return pathIdentity{Path: path, Device: uint64(stat.Dev), Inode: stat.Ino}
}

func ownedPrivate(info os.FileInfo, mode os.FileMode) bool {
	return info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) && info.Mode().Perm() == mode
}

func openRegular(path string) (*os.File, os.FileInfo, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, errors.Join(runtime.ErrInvalid, err)
	}
	return file, info, nil
}

func measureExecutable(path string) (executableIdentity, error) {
	file, info, err := openRegular(path)
	if err != nil {
		return executableIdentity{}, err
	}
	defer file.Close()
	if info.Mode().Perm()&0111 == 0 || info.Mode().Perm()&0022 != 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return executableIdentity{}, runtime.ErrInvalid
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, maxExecutable+1))
	if err != nil || size == 0 || size > maxExecutable {
		return executableIdentity{}, errors.Join(runtime.ErrInvalid, err)
	}
	return executableIdentity{File: identityOf(path, info), Hash: hex.EncodeToString(hash.Sum(nil))}, nil
}

func readPrivateFile(path string, limit int64) ([]byte, error) {
	file, info, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if !ownedPrivate(info, 0600) {
		return nil, runtime.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, runtime.ErrInvalid
	}
	return data, err
}

func storageMarker(root string, create bool) (string, error) {
	path := filepath.Join(root, markerName)
	data, err := readPrivateFile(path, 64)
	if create && errors.Is(err, os.ErrNotExist) {
		var token [32]byte
		if _, err := rand.Read(token[:]); err != nil {
			return "", err
		}
		if err := publishIfAbsent(path, []byte(hex.EncodeToString(token[:]))); err != nil {
			return "", err
		}
		data, err = readPrivateFile(path, 64)
	}
	if _, decodeErr := hex.DecodeString(string(data)); err != nil || decodeErr != nil || len(data) != 64 {
		return "", errors.Join(runtime.ErrInvalid, err)
	}
	return string(data), nil
}

func installPrivateFile(path string, expected []byte) error {
	actual, err := readPrivateFile(path, int64(len(expected)))
	if errors.Is(err, os.ErrNotExist) {
		if err := publishIfAbsent(path, expected); err != nil {
			return err
		}
		actual, err = readPrivateFile(path, int64(len(expected)))
	}
	if err != nil || !bytes.Equal(actual, expected) {
		return errors.Join(runtime.ErrConflict, err)
	}
	return nil
}

// Publish without replacing an identity that another constructor has created.
func publishIfAbsent(path string, content []byte) error {
	root := filepath.Dir(path)
	temp, err := os.CreateTemp(root, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(content); err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		return err
	}
	if err := os.Link(temp.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	rootFile, err := os.Open(root)
	if err != nil {
		return err
	}
	return errors.Join(rootFile.Sync(), rootFile.Close())
}

func fingerprint(value any) string {
	encoded, _ := json.Marshal(value) // Only the fixed, JSON-safe identity structs call this.
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}
