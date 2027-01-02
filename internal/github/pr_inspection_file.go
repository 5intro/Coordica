package github

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/repopath"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const prFileMaxBytes = 128 << 10

type inspectionFile struct {
	Path         string  `json:"filename"`
	PreviousPath string  `json:"previous_filename"`
	SHA          string  `json:"sha"`
	Status       string  `json:"status"`
	Additions    int     `json:"additions"`
	Deletions    int     `json:"deletions"`
	Changes      int     `json:"changes"`
	Patch        *string `json:"patch"`
}

func validInspectionFilePath(p string) bool {
	return len(p) > 0 && len(p) <= 1024 && repopath.ValidatePath(p) == nil && !repopath.ScopeSensitivePath(p) && !strings.ContainsAny(p, "\r\n\t") && len(strings.Split(p, "/")) <= 32
}

var hunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@(?: .*)?$`)

// Check every hunk and aggregate counts. Incomplete or omitted patches are not served.
func completeInspectionPatch(patch string, additions, deletions int) bool {
	if len(patch) == 0 || len(patch) > prFileMaxBytes || !utf8.ValidString(patch) || strings.ContainsRune(patch, 0) {
		return false
	}
	lines := strings.Split(strings.TrimSuffix(patch, "\n"), "\n")
	ow, nw, og, ng, ta, td := 0, 0, 0, 0, 0, 0
	oldEnd, newEnd := 0, 0
	started := false
	for _, line := range lines {
		if m := hunkHeader.FindStringSubmatch(line); m != nil {
			if started && (og != ow || ng != nw) {
				return false
			}
			os, e := strconv.Atoi(m[1])
			if e != nil {
				return false
			}
			ns, e := strconv.Atoi(m[3])
			if e != nil {
				return false
			}
			ow, nw = 1, 1
			if m[2] != "" {
				ow, e = strconv.Atoi(m[2])
				if e != nil {
					return false
				}
			}
			if m[4] != "" {
				nw, e = strconv.Atoi(m[4])
				if e != nil {
					return false
				}
			}
			if ow > prFileMaxBytes || nw > prFileMaxBytes || os > 1<<30 || ns > 1<<30 || started && (os < oldEnd || ns < newEnd) {
				return false
			}
			oldEnd, newEnd = os+ow, ns+nw
			og, ng = 0, 0
			started = true
			continue
		}
		if !started || len(line) == 0 {
			return false
		}
		switch line[0] {
		case ' ':
			og++
			ng++
		case '-':
			og++
			td++
		case '+':
			ng++
			ta++
		case '\\':
			if line != "\\ No newline at end of file" {
				return false
			}
		default:
			return false
		}
		if og > ow || ng > nw || ta > additions || td > deletions {
			return false
		}
	}
	return started && og == ow && ng == nw && ta == additions && td == deletions
}
func escapedGitHubPath(name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// The Contents endpoint may dereference symbolic links. Walk Git object trees
// and insist on a verified immutable regular blob instead.
func (c *Client) inspectionBlob(ctx context.Context, commit, path, oid string) (string, error) {
	if !fullSHA.MatchString(commit) || !validInspectionFilePath(path) || !fullSHA.MatchString(oid) {
		return "", inspectionFail("file_identity_invalid")
	}
	var cm struct {
		SHA  string `json:"sha"`
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if e := c.request(ctx, http.MethodGet, "/git/commits/"+commit, nil, &cm); e != nil {
		return "", e
	}
	if cm.SHA != commit || !fullSHA.MatchString(cm.Tree.SHA) {
		return "", inspectionFail("file_identity_invalid")
	}
	tree := cm.Tree.SHA
	parts := strings.Split(path, "/")
	for i, part := range parts {
		var res struct {
			SHA       string `json:"sha"`
			Truncated *bool  `json:"truncated"`
			Entries   []struct {
				Path string `json:"path"`
				Mode string `json:"mode"`
				Type string `json:"type"`
				SHA  string `json:"sha"`
				Size *int   `json:"size"`
			} `json:"tree"`
		}
		if e := c.request(ctx, http.MethodGet, "/git/trees/"+tree, nil, &res); e != nil {
			return "", e
		}
		if res.SHA != tree || res.Truncated == nil || *res.Truncated {
			return "", inspectionFail("tree_incomplete")
		}
		found := false
		for _, entry := range res.Entries {
			if entry.Path != part {
				continue
			}
			if found || !fullSHA.MatchString(entry.SHA) {
				return "", inspectionFail("file_identity_invalid")
			}
			found = true
			if i < len(parts)-1 {
				if entry.Type != "tree" || entry.Mode != "040000" {
					return "", inspectionFail("unsupported_source_type")
				}
				tree = entry.SHA
				continue
			}
			if entry.Type != "blob" || entry.Mode != "100644" && entry.Mode != "100755" {
				return "", inspectionFail("unsupported_source_type")
			}
			if entry.SHA != oid {
				return "", inspectionFail("file_identity_invalid")
			}
			if entry.Size == nil || *entry.Size < 0 || *entry.Size > prFileMaxBytes {
				return "", inspectionFail("source_too_large")
			}
		}
		if !found {
			return "", inspectionFail("file_missing")
		}
	}
	var blob struct {
		SHA      string `json:"sha"`
		Size     int    `json:"size"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if e := c.request(ctx, http.MethodGet, "/git/blobs/"+oid, nil, &blob); e != nil {
		return "", e
	}
	if blob.SHA != oid || blob.Size < 0 || blob.Size > prFileMaxBytes || blob.Encoding != "base64" || len(blob.Content) > prFileMaxBytes*2 {
		return "", inspectionFail("source_incomplete")
	}
	data, e := base64.StdEncoding.Strict().DecodeString(blob.Content)
	if e != nil || len(data) != blob.Size {
		return "", inspectionFail("source_incomplete")
	}
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	_, _ = h.Write(data)
	if hex.EncodeToString(h.Sum(nil)) != oid {
		return "", inspectionFail("source_digest_mismatch")
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", inspectionFail("unsupported_source_type")
	}
	return string(data), nil
}
func exactInspectionInput(a, b domain.PRInspectionSummary) bool {
	return a.RepositoryID == b.RepositoryID && a.Number == b.Number && a.Head == b.Head && a.Base == b.Base && a.HeadBranch == b.HeadBranch && a.BaseBranch == b.BaseBranch && a.HeadRepositoryID == b.HeadRepositoryID && a.State == b.State && a.Draft == b.Draft
}

// Separate GET-only view, with explicit caller-provided project path policy.
func (c *Client) ReadInspectedPRFile(ctx context.Context, remote string, expected domain.PRInspectionSummary, name string, allowed func(string) bool) (domain.PRInspectionFile, error) {
	empty := domain.PRInspectionFile{}
	if !c.MatchesRepositoryURL(remote) || expected.RepositoryID <= 0 || expected.Number <= 0 || allowed == nil || !validInspectionFilePath(name) || !allowed(name) {
		return empty, inspectionFail("file_scope_denied")
	}
	repo, e := c.inspectionRepository(ctx)
	if e != nil {
		return empty, e
	}
	if repo.ID != expected.RepositoryID {
		return empty, inspectionFail("repository_identity_mismatch")
	}
	pullPath := "/pulls/" + strconv.Itoa(expected.Number)
	read := func() (domain.PRInspectionSummary, int, error) {
		var row struct {
			inspectionPull
			ChangedFiles *int `json:"changed_files"`
		}
		if e := c.request(ctx, http.MethodGet, pullPath, nil, &row); e != nil {
			return expected, 0, e
		}
		if row.Number != expected.Number || row.ChangedFiles == nil || *row.ChangedFiles < 0 || *row.ChangedFiles >= inspectionPageLimit*100 {
			return expected, 0, inspectionFail("file_list_incomplete")
		}
		s, e := c.inspectionSummary(repo, row.inspectionPull)
		return s, *row.ChangedFiles, e
	}
	first, count, e := read()
	if e != nil {
		return empty, e
	}
	if !exactInspectionInput(first, expected) {
		return empty, inspectionFail("pr_changed_during_read")
	}
	files, e := getInspectionPages[inspectionFile](ctx, c, pullPath+"/files")
	if e != nil {
		return empty, e
	}
	if len(files) != count {
		return empty, inspectionFail("file_list_incomplete")
	}
	var chosen *inspectionFile
	seen := map[string]bool{}
	for i := range files {
		f := &files[i]
		if seen[f.Path] || f.Path == "" {
			return empty, inspectionFail("file_list_incomplete")
		}
		seen[f.Path] = true
		if f.Path == name {
			chosen = f
		}
	}
	if chosen == nil {
		return empty, inspectionFail("file_missing")
	}
	f := *chosen
	if f.PreviousPath != "" && (!validInspectionFilePath(f.PreviousPath) || !allowed(f.PreviousPath)) {
		return empty, inspectionFail("file_scope_denied")
	}
	switch f.Status {
	case "added", "removed", "modified", "renamed", "copied", "changed", "unchanged":
	default:
		return empty, inspectionFail("invalid_file_status")
	}
	if (f.Status == "renamed" || f.Status == "copied") && f.PreviousPath == "" {
		return empty, inspectionFail("file_identity_invalid")
	}
	if f.Additions < 0 || f.Deletions < 0 || f.Additions > 1<<30 || f.Deletions > 1<<30 || f.Changes != f.Additions+f.Deletions {
		return empty, inspectionFail("file_identity_invalid")
	}
	out := domain.PRInspectionFile{Head: first.Head, Base: first.Base, Path: name, PreviousPath: f.PreviousPath, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Changes: f.Changes, DiffURL: first.URL + "/files", DiffState: "patch_unavailable", SourceState: "source_unavailable"}
	if f.Patch != nil && completeInspectionPatch(*f.Patch, f.Additions, f.Deletions) {
		out.DiffState = "complete"
		out.Diff = *f.Patch
	} else if f.Patch != nil && len(*f.Patch) > 0 {
		out.DiffState = "patch_incomplete"
	}
	switch {
	case f.Status == "removed":
		out.SourceState = "removed_from_head"
	case first.HeadRepositoryID != repo.ID:
		out.SourceState = "fork_source_unverified"
	default:
		source, e := c.inspectionBlob(ctx, first.Head, name, f.SHA)
		if e != nil {
			out.SourceState = InspectionErrorCode(e)
		} else {
			out.SourceOID = f.SHA
			out.Source = source
			out.SourceState = "complete"
			out.SourceURL = "https://github.com/" + c.repository + "/blob/" + first.Head + "/" + escapedGitHubPath(name)
		}
	}
	second, count2, e := read()
	if e != nil {
		return empty, e
	}
	if !exactInspectionInput(first, second) || count != count2 || !first.UpdatedAt.Equal(second.UpdatedAt) {
		return empty, inspectionFail("pr_changed_during_read")
	}
	credential, e := c.token()
	if e != nil {
		return empty, inspectionFail("credentials_invalid")
	}
	// A checked-out source must not disclose even an unusual custom token
	// whose spelling does not match generic secret patterns.
	if strings.Contains(out.Diff, credential) {
		out.Diff = ""
		out.DiffState = "credential_detected"
	}
	if strings.Contains(out.Source, credential) {
		out.Source = ""
		out.SourceState = "credential_detected"
	}
	return out, nil
}
