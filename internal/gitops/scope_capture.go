package gitops

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type ScopeCapturedChange struct {
	Path    string
	Status  string
	SHA256  string
	Size    int64
	Mode    string
	BaseOID string
	Data    []byte `json:"-"`
}
type ScopeCapture struct {
	Changes      []ScopeCapturedChange
	OmittedCount int
}

const maxScopeCaptureFile = 2 << 20
const maxScopeCaptureBytes = 64 << 20

// CaptureScopeChanges preserves the actual quiescent worktree relative to the
// original commit without modifying HEAD, index, or files. Ordinary outside-
// scope tracked files may be compared locally to detect unexpected edits, but
// are never copied. Protected/sensitive/link paths never have content opened.
func (g *Client) CaptureScopeChanges(ctx context.Context, repo string, base OID, allowed, protected []string) (ScopeCapture, error) {
	result := ScopeCapture{Changes: []ScopeCapturedChange{}}
	if err := g.snapshotRepository(ctx, repo); err != nil {
		return result, err
	}
	tree, err := g.scopeTree(ctx, repo, base)
	if err != nil {
		return result, err
	}
	head, err := g.Head(ctx, repo)
	if err != nil {
		return result, err
	}
	if head != base {
		ok, err := g.IsAncestor(ctx, repo, base, head)
		if err != nil || !ok {
			return result, ErrCAS
		}
	}
	scope, err := NewScope(allowed, protected)
	if err != nil {
		return result, err
	}
	index, hidden, err := g.scopeCaptureIndex(ctx, repo)
	if err != nil {
		return result, err
	}

	fs, err := os.OpenRoot(repo)
	if err != nil {
		return result, err
	}
	defer fs.Close()
	names := map[string]bool{}
	for name := range tree {
		names[name] = true
	}
	for name := range index {
		names[name] = true
	}
	visited := 0
	err = filepath.WalkDir(repo, func(file string, d os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return walkErr
		}
		name, err := filepath.Rel(repo, file)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if name == "." {
			return nil
		}
		if name == ".git" {
			return filepath.SkipDir
		}
		visited++
		if visited > 30000 {
			return ErrOutputLimit
		}
		if ValidatePath(name) != nil {
			return ErrUnsupportedObject
		}
		if d.IsDir() {
			if ScopeSensitivePath(name) {
				// New ignored/private directories are omitted without descending.
				known := false
				for n := range tree {
					if strings.HasPrefix(n, name+"/") {
						known = true
						break
					}
				}
				if !known || scope.Check([]string{name}).Allowed {
					result.OmittedCount++
				}
				return filepath.SkipDir
			}
			return nil
		}
		names[name] = true
		return nil
	})
	if err != nil {
		return result, err
	}
	list := make([]string, 0, len(names))
	for n := range names {
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool {
		a := scope.Check([]string{list[i]}).Allowed
		b := scope.Check([]string{list[j]}).Allowed
		if a != b {
			return a
		}
		return list[i] < list[j]
	})
	var total, readBytes int64
	var stats map[string]scopeIndexStat
	for _, name := range list {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		old, tracked := tree[name]
		decision := scope.Check([]string{name})
		if hidden[name] {
			result.OmittedCount++
			continue
		}
		idx, indexed := index[name]
		indexDiff := indexed != tracked || indexed && (idx.oid != old.oid || idx.mode != old.mode)
		special := ScopeSensitivePath(name) || len(decision.Protected) > 0 || tracked && (old.mode != "100644" && old.mode != "100755")
		if special {
			// Never open protected or private bytes. A changed index, replacement
			// link or changed physical metadata rules out complete preservation.
			info, statErr := safeScopeLstat(fs, name)
			if !tracked || indexDiff || statErr != nil || decision.Allowed || !info.Mode().IsRegular() {
				result.OmittedCount++
				continue
			}
			if stats == nil {
				stats, err = g.scopeIndexStats(ctx, repo)
				if err != nil {
					return result, err
				}
			}
			if !stats[name].matches(info, old.mode) {
				result.OmittedCount++
			}
			continue
		}
		if !tracked && !decision.Allowed {
			result.OmittedCount++
			continue
		}
		if readBytes >= 128<<20 {
			result.OmittedCount++
			continue
		}
		data, mode, exists, err := readScopeOrdinary(fs, name, old.mode)
		readBytes += int64(len(data))
		if err != nil {
			result.OmittedCount++
			continue
		}
		var actualOID string
		if exists {
			actualOID = scopeBlobOID(data, base)
			// An explicit CRLF checkout has different physical bytes from
			// its tree blob. Only recognize the exact built-in checkout
			// representation allowed by fixed base attributes. Never run a
			// Git content converter, and keep the original bytes for capture.
			if bytes.Contains(data, []byte("\r\n")) && (!tracked || actualOID != old.oid) {
				normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
				if !bytes.ContainsRune(normalized, '\r') && !bytes.ContainsRune(normalized, 0) &&
					bytes.Equal(data, bytes.ReplaceAll(normalized, []byte("\n"), []byte("\r\n"))) {
					oid := scopeBlobOID(normalized, base)
					if (tracked && oid == old.oid || indexed && oid == idx.oid) &&
						g.scopeBaseCRLF(ctx, repo, fs, base, scope, tree, name) {
						actualOID = oid
					}
				}
			}
		}
		if indexDiff && (indexed != exists || indexed && (idx.oid != actualOID || idx.mode != mode)) {
			// Distinct staged and physical versions cannot be represented by this
			// single working-diff receipt. Keep the original index/worktree intact,
			// retain representable authorized bytes, and withhold automatic resume.
			result.OmittedCount++
		}
		// A staged addition removed from disk has no physical diff, but its
		// index-only content still prevents a complete continuation.
		if !exists && !tracked {
			continue
		}
		if exists && tracked && actualOID == old.oid && mode == old.mode {
			continue
		}

		if !decision.Allowed {
			result.OmittedCount++
			continue
		}
		change := ScopeCapturedChange{Path: name, BaseOID: old.oid, Mode: mode}
		if !exists {
			change.Status = "deleted"
		} else {
			if tracked {
				change.Status = "modified"
			} else {
				change.Status = "added"
			}
			change.Size = int64(len(data))
			sum := sha256.Sum256(data)
			change.SHA256 = hex.EncodeToString(sum[:])
			change.Data = data
		}
		if len(result.Changes) >= 1000 || total+change.Size > maxScopeCaptureBytes {
			result.OmittedCount++
			continue
		}
		total += change.Size
		result.Changes = append(result.Changes, change)
	}
	if result.OmittedCount > 20000 {
		result.OmittedCount = 20000
	}
	sort.Slice(result.Changes, func(i, j int) bool { return result.Changes[i].Path < result.Changes[j].Path })
	observed, err := g.Head(ctx, repo)
	if err != nil || observed != head {
		return result, ErrCAS
	}
	return result, nil
}

func scopeBlobOID(data []byte, base OID) string {
	var h hash.Hash = sha1.New()
	if len(base) == 64 {
		h = sha256.New()
	}
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// Only fixed ordinary base-tree attribute files may participate. A mutable
// info/attributes override or protected attribute path makes this comparison
// unavailable, rather than reading it or trusting a current worktree override.
func (g *Client) scopeBaseCRLF(ctx context.Context, repo string, fs *os.Root, base OID, scope *Scope, tree map[string]scopeTreeEntry, name string) bool {
	if _, err := fs.Lstat(filepath.FromSlash(".git/info/attributes")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	parts := strings.Split(name, "/")
	for i := 0; i < len(parts); i++ {
		attr := strings.Join(append(append([]string{}, parts[:i]...), ".gitattributes"), "/")
		if entry, exists := tree[attr]; exists {
			if ScopeSensitivePath(attr) || len(scope.Check([]string{attr}).Protected) != 0 || entry.mode != "100644" && entry.mode != "100755" {
				return false
			}
		}
	}
	// check-attr resolves attributes, not file content, and invokes no filter.
	// Older Git with no --source support retains the conservative raw compare.
	names := []string{"text", "eol", "filter", "ident", "working-tree-encoding"}
	args := append([]string{"check-attr", "--source=" + string(base), "-z"}, names...)
	out, err := g.run(ctx, repo, []string{"GIT_ATTR_NOSYSTEM=1"}, append(args, "--", name)...)
	if err != nil {
		return false
	}
	fields := strings.Split(string(out), "\x00")
	if len(fields) != 3*len(names)+1 || fields[len(fields)-1] != "" {
		return false
	}
	for i, attr := range names {
		if fields[3*i] != name || fields[3*i+1] != attr {
			return false
		}
	}
	// Explicit eol=crlf with default/explicit text only, no other transforms.
	// text=auto is deliberately excluded: Git's binary heuristics are not
	// replicated by this limited exact checkout comparison.
	return (fields[2] == "set" || fields[2] == "unspecified") && fields[5] == "crlf" &&
		fields[8] == "unspecified" && fields[11] == "unspecified" && fields[14] == "unspecified"
}

// Check every component before opening. os.Root prevents path escapes even
// if another local process swaps a path between stat and open.
func safeScopeLstat(root *os.Root, name string) (os.FileInfo, error) {
	parts := strings.Split(name, "/")
	for i := range parts {
		p := filepath.FromSlash(strings.Join(parts[:i+1], "/"))
		info, err := root.Lstat(p)
		if err != nil {
			return nil, err
		}
		if i < len(parts)-1 {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return nil, ErrUnsupportedObject
			}
		} else {
			return info, nil
		}
	}
	return nil, ErrUnsupportedObject
}

// VerifyScopeFile checks the opened handle against the original ordinary
// directory entry before capture or any destructive restore operation.
func VerifyScopeFile(f *os.File, prior os.FileInfo) error {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(prior, info) || !singleScopeLink(f, info) {
		return ErrUnsupportedObject
	}
	return nil
}

func readScopeOrdinary(root *os.Root, name, oldMode string) ([]byte, string, bool, error) {
	prior, err := safeScopeLstat(root, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", false, nil
	}
	if err != nil || !prior.Mode().IsRegular() {
		return nil, "", false, ErrUnsupportedObject
	}
	if prior.Size() > maxScopeCaptureFile {
		return nil, "", false, ErrOutputLimit
	}
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, "", false, err
	}
	defer f.Close()
	if err = VerifyScopeFile(f, prior); err != nil {
		return nil, "", false, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxScopeCaptureFile+1))
	if err != nil {
		return nil, "", false, err
	}
	after, err := f.Stat()
	if err != nil || after.Size() != int64(len(data)) || after.Size() != prior.Size() || !after.ModTime().Equal(prior.ModTime()) || len(data) > maxScopeCaptureFile {
		return nil, "", false, ErrDirty
	}
	mode := "100644"
	if runtime.GOOS == "windows" {
		if oldMode == "100755" {
			mode = oldMode
		}
	} else if after.Mode().Perm()&0100 != 0 {
		mode = "100755"
	}
	return data, mode, true, nil
}

func (g *Client) scopeCaptureIndex(ctx context.Context, repo string) (map[string]scopeTreeEntry, map[string]bool, error) {
	index := map[string]scopeTreeEntry{}
	hidden := map[string]bool{}
	flags, err := g.run(ctx, repo, nil, "ls-files", "-v", "-z")
	if err != nil {
		return nil, nil, err
	}
	for _, record := range strings.Split(string(flags), "\x00") {
		if record == "" {
			continue
		}
		if len(record) < 3 || record[1] != ' ' || ValidatePath(record[2:]) != nil {
			return nil, nil, ErrUnsupportedObject
		}
		if record[0] != 'H' {
			hidden[record[2:]] = true
		}
	}
	out, err := g.run(ctx, repo, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, nil, err
	}
	for _, record := range strings.Split(string(out), "\x00") {
		if record == "" {
			continue
		}
		header, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 3 || ValidatePath(name) != nil {
			return nil, nil, ErrUnsupportedObject
		}
		if fields[2] != "0" {
			hidden[name] = true
			continue
		}
		index[name] = scopeTreeEntry{mode: fields[0], oid: fields[1], path: name}
	}
	return index, hidden, nil
}

type scopeIndexStat struct {
	sec, nsec, size int64
}

func (s scopeIndexStat) matches(info os.FileInfo, mode string) bool {
	if (mode != "100644" && mode != "100755") || s.sec == 0 || info.Size() != s.size || info.ModTime().Unix() != s.sec ||
		s.nsec != 0 && int64(info.ModTime().Nanosecond()) != s.nsec {
		return false
	}
	// Unix stat includes link count. Windows requires an open handle for
	// that check, which is deliberately unavailable for protected files.
	if runtime.GOOS == "windows" {
		return true
	}
	return (info.Mode().Perm()&0100 != 0) == (mode == "100755") && singleScopeLink(nil, info)
}

// Read only Git's cached stat metadata. Content-based Git status/diff can
// open protected files. Unknown --debug layouts withhold complete capture.
func (g *Client) scopeIndexStats(ctx context.Context, repo string) (map[string]scopeIndexStat, error) {
	out, err := g.run(ctx, repo, nil, "ls-files", "--debug", "-z")
	if err != nil {
		return nil, err
	}
	stats := make(map[string]scopeIndexStat)
	for rest := string(out); rest != ""; {
		name, fields, ok := strings.Cut(rest, "\x00")
		if !ok || ValidatePath(name) != nil {
			return map[string]scopeIndexStat{}, nil
		}
		var lines [5]string
		for i := range lines {
			lines[i], fields, ok = strings.Cut(fields, "\n")
			if !ok {
				return map[string]scopeIndexStat{}, nil
			}
		}
		var stat scopeIndexStat
		_, mtimeErr := fmt.Sscanf(strings.TrimSpace(lines[1]), "mtime: %d:%d", &stat.sec, &stat.nsec)
		_, sizeErr := fmt.Sscanf(strings.TrimSpace(lines[4]), "size: %d", &stat.size)
		if mtimeErr == nil && sizeErr == nil {
			stats[name] = stat
		}
		rest = fields
	}
	return stats, nil
}
