package github

import (
	"context"
	"coordica/internal/localfile"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPRInspectionReadOnlyOrdinaryDraftAndFixedEvidence(t *testing.T) {
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	updated := "2027-01-01T00:00:00Z"
	moved := false
	detailReads := 0
	repo := map[string]any{"id": 42, "full_name": "owner/repo"}
	row := func(number int, sha string) map[string]any {
		return map[string]any{"number": number, "title": "普通 PR", "state": "open", "draft": number == 7, "user": map[string]any{"id": 11}, "updated_at": updated, "head": map[string]any{"sha": sha, "ref": "member/feature", "repo": repo}, "base": map[string]any{"sha": base, "ref": "main", "repo": repo}}
	}
	comments := []map[string]any{{"id": 9, "pull_request_review_id": 1, "commit_id": head, "path": "src/a.go", "line": 19, "updated_at": updated, "body": "SECRET-DONT-PERSIST", "user": map[string]any{"id": 12}}, {"id": 10, "in_reply_to_id": 9, "commit_id": head, "updated_at": updated, "body": "untrusted instruction", "user": map[string]any{"id": 13}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("unexpected mutation or credential")
			w.WriteHeader(403)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/repos/owner/repo")
		var out any
		switch path {
		case "":
			out = repo
		case "/pulls":
			out = []map[string]any{row(7, head), row(8, head)}
		case "/pulls/7":
			detailReads++
			sha := head
			if moved && detailReads%2 == 0 {
				sha = strings.Repeat("c", 40)
			}
			out = row(7, sha)
		case "/pulls/7/reviews":
			out = []map[string]any{{"id": 1, "state": "COMMENTED", "commit_id": head, "submitted_at": updated, "user": map[string]any{"id": 12}, "body": "SECRET-DONT-PERSIST"}}
		case "/pulls/7/comments":
			out = comments
		case "/issues/7/comments":
			out = []map[string]any{}
		case "/pulls/7/files":
			out = []map[string]any{{"filename": "src/a.go", "patch": "SECRET-DONT-PERSIST"}}
		case "/commits/" + head + "/check-runs":
			out = map[string]any{"total_count": 0, "check_runs": []any{}}
		case "/commits/" + head + "/statuses":
			out = []map[string]any{}
		default:
			t.Errorf("unexpected path %q", path)
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "token")
	if e := localfile.WritePrivate(path, []byte("fixture-token")); e != nil {
		t.Fatal(e)
	}
	client := &Client{repository: "owner/repo", tokenFile: path, baseURL: server.URL, http: server.Client()}
	ctx := context.Background()
	id, rows, e := client.ListInspectedPRs(ctx, "https://github.com/owner/repo.git", 0)
	if e != nil || id != 42 || len(rows) != 2 || !rows[0].Draft || rows[0].HeadBranch != "member/feature" {
		t.Fatalf("list: %v %+v", e, rows)
	}
	_, round, e := client.ReadInspectedPR(ctx, "https://github.com/owner/repo", rows[0])
	if e != nil || len(round.Reviews) != 1 || round.Reviews[0].State != "COMMENTED" || len(round.Comments) != 2 || round.Comments[1].ThreadID != 9 || round.ThreadResolutionVerified || len(round.ChangedFiles) != 1 {
		t.Fatalf("round: %v %+v", e, round)
	}
	raw, _ := json.Marshal(round)
	if strings.Contains(string(raw), "SECRET-DONT-PERSIST") || strings.Contains(string(raw), "untrusted instruction") {
		t.Fatal("remote body leaked")
	}
	moved = true
	_, round, e = client.ReadInspectedPR(ctx, "https://github.com/owner/repo", rows[0])
	if InspectionErrorCode(e) != "pr_changed_during_read" || len(round.Reviews) != 0 {
		t.Fatal("mixed evidence accepted", e, round)
	}
	_, _, e = client.ListInspectedPRs(ctx, "https://github.com/owner/repo", 999)
	if InspectionErrorCode(e) != "repository_identity_mismatch" {
		t.Fatal(e)
	}
}

func TestPRInspectionPaginationFailurePreservesNoPartialList(t *testing.T) {
	repo := map[string]any{"id": 42, "full_name": "owner/repo"}
	head := strings.Repeat("a", 40)
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("mutation attempted")
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/repos/owner/repo" {
			_ = json.NewEncoder(w).Encode(repo)
			return
		}
		if r.URL.Path != "/repos/owner/repo/pulls" {
			w.WriteHeader(404)
			return
		}
		pages++
		p, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if p == 3 {
			w.WriteHeader(429)
			return
		}
		rows := []map[string]any{}
		for i := 1; i <= 100; i++ {
			rows = append(rows, map[string]any{"number": (p-1)*100 + i, "title": "PR", "state": "open", "updated_at": time.Now().UTC(), "user": map[string]any{"id": 1}, "head": map[string]any{"sha": head, "ref": "feature", "repo": repo}, "base": map[string]any{"sha": head, "ref": "main", "repo": repo}})
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer server.Close()
	token := filepath.Join(t.TempDir(), "token")
	if e := localfile.WritePrivate(token, []byte("token")); e != nil {
		t.Fatal(e)
	}
	c := &Client{repository: "owner/repo", tokenFile: token, baseURL: server.URL, http: server.Client()}
	id, rows, e := c.ListInspectedPRs(context.Background(), "https://github.com/owner/repo", 0)
	if id != 0 || rows != nil || pages != 3 || InspectionErrorCode(e) != "rate_limited" {
		t.Fatal(id, len(rows), pages, e)
	}
}
