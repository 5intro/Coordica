package gitops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// MaterializedDigest binds the exact regular-file paths and actual checkout
// bytes under an isolated fixed commit. Git cleanliness alone can normalize
// line endings and attributes; this additionally verifies the real bytes that
// the next Agent will see. No content, filename, or per-file secret is exposed.
func (g *Client) MaterializedDigest(ctx context.Context, repo string, commit OID) (string, error) {
	if err := g.VerifyClean(ctx, repo, commit); err != nil {
		return "", err
	}
	tree, err := g.scopeTree(ctx, repo, commit)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(repo)
	if err != nil {
		return "", err
	}
	defer root.Close()
	paths := make([]string, 0, len(tree))
	for name := range tree {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	h := sha256.New()
	fmt.Fprintf(h, "coordica-fixed-material-v1\x00%s\x00", commit)
	var total int64
	const maxBytes = int64(2 << 30)
	for _, name := range paths {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		entry := tree[name]
		if entry.mode != "100644" && entry.mode != "100755" {
			return "", ErrUnsupportedObject
		}
		prior, err := safeScopeLstat(root, name)
		if err != nil || !prior.Mode().IsRegular() {
			return "", ErrUnsupportedObject
		}
		if prior.Size() < 0 || prior.Size() > maxBytes-total {
			return "", ErrOutputLimit
		}
		total += prior.Size()
		file, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return "", err
		}
		if err = VerifyScopeFile(file, prior); err != nil {
			file.Close()
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00", name, entry.mode, prior.Size())
		read, err := io.Copy(h, io.LimitReader(file, prior.Size()+1))
		after, statErr := file.Stat()
		file.Close()
		if err != nil || statErr != nil || read != prior.Size() || !os.SameFile(after, prior) || after.Size() != prior.Size() || !after.ModTime().Equal(prior.ModTime()) {
			return "", ErrDirty
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
