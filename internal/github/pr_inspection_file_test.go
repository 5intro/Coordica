package github

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/localfile"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPRInspectionFileCompletePatch(t *testing.T) {
	for _, tc := range []struct {
		patch      string
		adds, dels int
		want       bool
	}{
		{"@@ -1 +1 @@\n-old\n+new", 1, 1, true},
		{"@@ -1,2 +1,2 @@\n-old\n+new", 1, 1, false},
		{"@@ -1,0 +1 @@\n+new\n\\ No newline at end of file", 1, 0, true},
		{"@@ -1 +1 @@\n-old\n+new", 2, 1, false},
		{"@@ -1 +1 @@\n-old\n+new\n@@ -1 +1 @@\n-old\n+new", 2, 2, false},
	} {
		if got := completeInspectionPatch(tc.patch, tc.adds, tc.dels); got != tc.want {
			t.Fatalf("%q got=%t", tc.patch, got)
		}
	}
}
func TestPRInspectionFileImmutableSourceAndFailureBoundaries(t *testing.T) {
	head, base, tree := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	source := "new\n"
	hash := sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(source), source)))
	oid := hex.EncodeToString(hash[:])
	repo := map[string]any{"id": 42, "full_name": "owner/repo"}
	stamp := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	mode := "regular"
	blobCalls, pullReads := 0, 0
	row := func() map[string]any {
		pullReads++
		h := head
		if mode == "moved" && pullReads%2 == 0 {
			h = strings.Repeat("d", 40)
		}
		n := 1
		if mode == "incomplete_list" {
			n = 2
		}
		return map[string]any{"number": 7, "title": "ordinary", "state": "open", "draft": false, "user": map[string]any{"id": 11}, "updated_at": stamp, "head": map[string]any{"sha": h, "ref": "feature", "repo": repo}, "base": map[string]any{"sha": base, "ref": "main", "repo": repo}, "changed_files": n}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("mutation requested")
			w.WriteHeader(403)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/repos/owner/repo")
		var data any
		switch p {
		case "":
			data = repo
		case "/pulls/7":
			data = row()
		case "/pulls/7/files":
			file := map[string]any{"filename": "file.txt", "sha": oid, "status": "modified", "additions": 1, "deletions": 1, "changes": 2, "patch": "@@ -1 +1 @@\n-old\n+new"}
			if mode == "truncated_patch" {
				file["patch"] = "@@ -1,2 +1,2 @@\n-old\n+new"
			}
			if mode == "protected_rename" {
				file["status"] = "renamed"
				file["previous_filename"] = "protected/old.txt"
			}
			data = []map[string]any{file}
		case "/git/commits/" + head:
			data = map[string]any{"sha": head, "tree": map[string]any{"sha": tree}}
		case "/git/trees/" + tree:
			fileMode := "100644"
			if mode == "symlink" {
				fileMode = "120000"
			}
			data = map[string]any{"sha": tree, "truncated": false, "tree": []map[string]any{{"path": "file.txt", "mode": fileMode, "type": "blob", "sha": oid, "size": len(source)}}}
		case "/git/blobs/" + oid:
			blobCalls++
			text := source
			if mode == "wrong_digest" {
				text = "bad\n"
			}
			data = map[string]any{"sha": oid, "encoding": "base64", "size": len(text), "content": base64.StdEncoding.EncodeToString([]byte(text))}
		default:
			t.Errorf("unexpected endpoint %s", p)
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(data)
	}))
	defer server.Close()
	token := filepath.Join(t.TempDir(), "token")
	if e := localfile.WritePrivate(token, []byte("fixture-token")); e != nil {
		t.Fatal(e)
	}
	c := &Client{repository: "owner/repo", tokenFile: token, baseURL: server.URL, http: server.Client()}
	expected := domain.PRInspectionSummary{RepositoryID: 42, Number: 7, Head: head, Base: base, HeadBranch: "feature", BaseBranch: "main", HeadRepositoryID: 42, State: "open", UpdatedAt: stamp}
	read := func() (domain.PRInspectionFile, error) {
		return c.ReadInspectedPRFile(context.Background(), "https://github.com/owner/repo", expected, "file.txt", func(p string) bool { return !strings.HasPrefix(p, "protected/") })
	}
	out, e := read()
	if e != nil || out.Source != source || out.SourceOID != oid || out.DiffState != "complete" || out.SourceState != "complete" {
		t.Fatal(e, out)
	}
	mode = "truncated_patch"
	out, e = read()
	if e != nil || out.Diff != "" || out.DiffState != "patch_incomplete" || out.SourceState != "complete" {
		t.Fatal(e, out)
	}
	mode = "symlink"
	before := blobCalls
	out, e = read()
	if e != nil || out.Source != "" || out.SourceState != "unsupported_source_type" || blobCalls != before {
		t.Fatal(e, out, blobCalls)
	}
	mode = "wrong_digest"
	out, e = read()
	if e != nil || out.Source != "" || out.SourceState != "source_digest_mismatch" {
		t.Fatal(e, out)
	}
	mode = "protected_rename"
	before = blobCalls
	out, e = read()
	if InspectionErrorCode(e) != "file_scope_denied" || out.Diff != "" || blobCalls != before {
		t.Fatal(e, out)
	}
	mode = "incomplete_list"
	out, e = read()
	if InspectionErrorCode(e) != "file_list_incomplete" || out.Diff != "" {
		t.Fatal(e, out)
	}
	mode = "moved"
	pullReads = 0
	out, e = read()
	if InspectionErrorCode(e) != "pr_changed_during_read" || out.Diff != "" || out.Source != "" {
		t.Fatal(e, out)
	}
}
