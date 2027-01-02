package gitops

import (
	"context"
	"strconv"
	"strings"
)

// ReadTestSources is a bounded, best-effort inventory of selected immutable
// regular blobs. It never reads worktrees, symlinks or submodules. Omitted
// files are counted, not interpreted as absent tests. Callers own path policy.
func (r SourceReader) ReadTestSources(ctx context.Context, repo string, commit OID,
	include func(string) bool, consume func(string, string) error) (int, error) {
	if r.Git == nil {
		return 0, ErrUnsafeConfig
	}
	if err := r.Git.RequireCommit(ctx, repo, commit); err != nil {
		return 0, err
	}
	raw, err := readSourceManifest(ctx, r.Git, repo, commit)
	if err != nil {
		return 0, err
	}
	records := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	if len(records) > 20000 {
		return 0, &SourceInventoryError{Cause: ErrOutputLimit}
	}
	var selected []sourceBlob
	omitted, total := 0, 0
	for _, record := range records {
		if record == "" {
			continue
		}
		header, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 4 || ValidatePath(name) != nil {
			return 0, &SourceInventoryError{Cause: ErrUnsupportedObject}
		}
		if !include(name) {
			continue
		}
		size, err := strconv.Atoi(fields[3])
		if err != nil || size < 0 || size > 256<<10 || total+size > 16<<20 ||
			len(selected) >= 2000 || fields[0] != "100644" && fields[0] != "100755" ||
			fields[1] != "blob" || validIDs(OID(fields[2])) != nil {
			omitted++
			continue
		}
		total += size
		selected = append(selected, sourceBlob{path: name, oid: fields[2], size: size})
	}
	return omitted, r.readSourceBatch(ctx, repo, selected, consume)
}
