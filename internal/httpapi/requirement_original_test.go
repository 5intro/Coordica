package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

const importPath = "/api/v1/requirements/import"

func httpPlan(text string) domain.RequirementImport {
	return domain.RequirementImport{
		ProjectID: "project", Title: "书签", Body: "只记录阅读进度。",
		Filename: "规划书.md", ContentBase64: base64.StdEncoding.EncodeToString([]byte(text)),
	}
}

func TestRequirementImportHTTPAuthorizationAndInvalidFiles(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	input := httpPlan("仅保留于原件的附注")
	encoded, _ := json.Marshal(input)
	for _, tc := range []struct {
		handler http.Handler
		token   string
		want    int
	}{
		{admin, "", http.StatusUnauthorized},
		{admin, b.chat.Token, http.StatusForbidden},
		{admin, f.node.Token, http.StatusForbidden},
		{runner, f.owner, http.StatusNotFound},
	} {
		if w := boundaryRequest(tc.handler, "POST", importPath, tc.token, string(encoded)); w.Code != tc.want {
			t.Fatalf("write returned %d, want %d", w.Code, tc.want)
		}
	}
	for _, invalid := range []string{
		"", "\xef\xbb\xbf\r\n", "中\xff", "文\x00本", strings.Repeat("x", domain.MaxRequirementOriginalBytes+1),
	} {
		body, _ := json.Marshal(httpPlan(invalid))
		if w := boundaryRequest(admin, "POST", importPath, f.owner, string(body)); w.Code != http.StatusBadRequest {
			t.Fatal("invalid file was accepted", w.Code)
		}
	}
	for _, extra := range []string{`"filename":"other.md"`, `"sha256":"guess"`, `"source_node_id":"someone"`} {
		if w := boundaryRequest(admin, "POST", importPath, f.owner, "{"+extra+","+string(encoded[1:])); w.Code != http.StatusBadRequest {
			t.Fatal("unexpected provenance or duplicate field was accepted", w.Code)
		}
	}
	wrong := input
	wrong.ProjectID = "other"
	post := recorderScopeCaller{admin, f.owner}
	if _, err := post.Do(t.Context(), "POST", importPath, "new", wrong); err == nil {
		t.Fatal("accepted wrong project")
	}
	raw, err := post.Do(t.Context(), "POST", importPath, "new", input)
	var saved domain.Requirement
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.ID == "" {
		t.Fatal("valid upload failed", err)
	}
	path := "/api/v1/requirements/" + saved.ID
	for _, check := range []struct {
		handler http.Handler
		token   string
		path    string
		want    int
	}{
		{admin, "", path + "/original", http.StatusUnauthorized},
		{admin, b.chat.Token, path + "/original", http.StatusForbidden},
		{admin, f.node.Token, path + "/original", http.StatusForbidden},
		{runner, f.owner, path + "/original", http.StatusNotFound},
		{admin, f.owner, "/api/v1/requirements/absent/original", http.StatusNotFound},
		{admin, f.owner, "/api/v1/state", http.StatusOK},
		{admin, f.owner, "/api/v1/export", http.StatusOK},
		{runner, f.node.Token, "/api/v1/runner/state", http.StatusOK},
	} {
		w := boundaryRequest(check.handler, "GET", check.path, check.token, "")
		if w.Code != check.want || strings.Contains(w.Body.String(), input.Filename) || strings.Contains(w.Body.String(), input.ContentBase64) {
			t.Fatalf("%s: unexpected status or original in response (%d)", check.path, w.Code)
		}
	}
	w := boundaryRequest(admin, "GET", "/api/v1/state", f.owner, "")
	var state domain.Snapshot
	if json.Unmarshal(w.Body.Bytes(), &state) != nil || len(state.Requirements) != 1 || state.Requirements[0].ID != saved.ID {
		t.Fatal("rejected inputs created requirements")
	}
	assertPreparationPaused(t, b)
}

func TestRequirementImportHTTPConcurrentRetryAndColdRead(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	ctx := t.Context()
	post := recorderScopeCaller{f.server.AdminHandler(), f.owner}
	const first = "\ufeff# 书签\r\n进度甲  \r\n"
	in := httpPlan(first)
	var group sync.WaitGroup
	receipts := make([]json.RawMessage, 4)
	for i := range receipts {
		group.Go(func() {
			res, err := post.Do(ctx, "POST", importPath, "lost-response", in)
			if err != nil {
				t.Error(err)
			}
			receipts[i] = res
		})
	}
	group.Wait()
	var saved domain.Requirement
	if json.Unmarshal(receipts[0], &saved) != nil || saved.ContentRevision != 1 || saved.Body != in.Body {
		t.Fatal("missing original receipt")
	}
	for _, raw := range receipts[1:] {
		if !bytes.Equal(raw, receipts[0]) {
			t.Fatal("concurrent retry produced another receipt")
		}
	}
	other := httpPlan("\ufeff# 书签\r\n进度乙  \r\n")
	changed := in
	changed.Body = "不同的编辑结果"
	for _, conflict := range []domain.RequirementImport{other, changed} {
		if _, err := post.Do(ctx, "POST", importPath, "lost-response", conflict); err == nil || !strings.Contains(err.Error(), "idempotency_conflict") {
			t.Fatal("reused key did not reject changed content", err)
		}
	}
	raw, err := post.Do(ctx, "POST", importPath, "another-file", other)
	var second domain.Requirement
	if err != nil || json.Unmarshal(raw, &second) != nil || second.ID == saved.ID {
		t.Fatal("same name, different files must not alias", err)
	}
	dir := f.server.Service.Dir
	if err := f.server.Service.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	admin := (&Server{Service: app.New(db, dir)}).AdminHandler()
	replayed, err := (recorderScopeCaller{admin, f.owner}).Do(ctx, "POST", importPath, "lost-response", in)
	if err != nil || !bytes.Equal(replayed, receipts[0]) {
		t.Fatal("restart lost the idempotency receipt", err)
	}
	var state domain.Snapshot
	w := boundaryRequest(admin, "GET", "/api/v1/state", f.owner, "")
	if json.Unmarshal(w.Body.Bytes(), &state) != nil || len(state.Requirements) != 2 || len(state.Tasks)+len(state.Runs) != 0 {
		t.Fatal("replay created extra work")
	}
	count := 0
	for _, event := range state.Events {
		if event.Kind == "requirement.created" {
			count++
		}
	}
	if count != 2 {
		t.Fatal("unexpected number of creation events", count)
	}
	for id, original := range map[string]domain.RequirementImport{saved.ID: in, second.ID: other} {
		checkHTTPOriginal(t, admin, f.owner, id, original)
	}
}

func checkHTTPOriginal(t *testing.T, admin http.Handler, owner, id string, in domain.RequirementImport) {
	t.Helper()
	path := "/api/v1/requirements/" + id
	data, _ := base64.StdEncoding.DecodeString(in.ContentBase64)
	want := domain.RequirementOriginal{Filename: in.Filename, SizeBytes: int64(len(data)), SHA256: app.Hash(string(data)), ContentRevision: 1}
	var detail domain.RequirementDetail
	w := boundaryRequest(admin, "GET", path+"?before=1", owner, "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &detail) != nil || detail.Original == nil ||
		*detail.Original != want || strings.Contains(w.Body.String(), in.ContentBase64) {
		t.Fatal("expected only original metadata in detail")
	}
	var download domain.RequirementOriginalDownload
	w = boundaryRequest(admin, "GET", path+"/original", owner, "")
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &download) != nil ||
		download.Original != want || download.RequirementID != id || download.ContentBase64 != in.ContentBase64 {
		t.Fatal("unexpected original or permission boundary after restart")
	}
}
