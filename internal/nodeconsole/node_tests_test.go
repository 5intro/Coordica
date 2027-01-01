package nodeconsole

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"coordica/internal/domain"
)

func TestLocalOwnTestsProxyExactScopedEndpoints(t *testing.T) {
	input := domain.NodeTestSave{ExpectedVersion: 0, PermissionVersion: 1, Test: domain.NodeTestDraft{ID: "test1", TaskID: "claimed", Name: "Own check", Description: "desc", Procedure: "manual steps", ExpectedResult: "expected", Enabled: true}}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	result := domain.NodeTest{ID: input.Test.ID, TaskID: input.Test.TaskID, Name: input.Test.Name, Description: input.Test.Description, Procedure: input.Test.Procedure, ExpectedResult: input.Test.ExpectedResult, Enabled: input.Test.Enabled, NodeID: "own", Version: 1}
	calls := 0
	handler := (&Server{ExpectedNodeID: "own", API: clientFunc(func(ctx context.Context, method, path, key string, in any) (json.RawMessage, error) {
		calls++
		if path != "/api/v1/runner/tests" {
			t.Fatal("non-scoped API", path)
		}
		if method == http.MethodGet {
			return json.Marshal(domain.NodeTestsSnapshot{Permission: domain.NodeTestPermission{NodeID: "own", Enabled: true, Version: 1}, Tests: []domain.NodeTest{result}})
		}
		if method != http.MethodPost || key != "browser-key" || in != input {
			t.Fatal("request contract changed", method, key, in)
		}
		return json.Marshal(result)
	})}).Handler()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, localRequest("GET", "/api/v1/local/tests", ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Own check") {
		t.Fatal("own test lookup", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, localRequest("POST", "/api/v1/local/tests", string(raw)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "own") {
		t.Fatal("own test save", w.Code, w.Body.String())
	}
	for _, req := range []*http.Request{
		localRequest("GET", "/api/v1/local/tests?node_id=foreign", ""),
		localRequest("POST", "/api/v1/local/tests", strings.Replace(string(raw), "\"enabled\":true", "\"enabled\":true,\"enabled\":false", 1)),
		localRequest("POST", "/api/v1/local/tests", strings.Replace(string(raw), "\"enabled\":true", "\"enabled\":true,\"node_id\":\"foreign\"", 1)),
		localRequest("POST", "/api/v1/nodes/own/tests/permission", `{"enabled":true}`),
	} {
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code == http.StatusOK {
			t.Fatal("unexpected request accepted", req.URL, w.Body.String())
		}
	}
	cross := localRequest("POST", "/api/v1/local/tests", string(raw))
	cross.Header.Set("Origin", "http://foreign.example")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, cross)
	if w.Code != http.StatusForbidden || calls != 2 {
		t.Fatal("cross-origin or unsafe local route called Center", w.Code, calls)
	}
}

func TestLocalOwnTestsProxyRejectsMismatchedOrDisabledRecords(t *testing.T) {
	for _, body := range []string{
		`{"permission":{"node_id":"foreign","enabled":true,"version":1},"tests":[],"checks":[]}`,
		`{"permission":{"node_id":"own","enabled":false,"version":2},"tests":[{"id":"test","node_id":"own","task_id":"task","version":1}]}`,
		`{"permission":{"node_id":"own","enabled":true,"version":1},"tests":[{"id":"test","node_id":"foreign","task_id":"task","version":1}]}`,
		`{"permission":{"node_id":"own","enabled":true,"version":1},"tests":[],"executions":[{"id":"x","node_id":"foreign","task_id":"t","run_id":"r","checks":[{"name":"check"}]}]}`,
		`{"permission":{"node_id":"own","enabled":true,"version":1},"tests":[],"executions":[{"id":"x","node_id":"own","task_id":"t","run_id":"r","checks":[{"name":"check","output":"not authorized"}]}]}`,
	} {
		h := (&Server{ExpectedNodeID: "own", API: clientFunc(func(context.Context, string, string, string, any) (json.RawMessage, error) { return []byte(body), nil })}).Handler()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, localRequest("GET", "/api/v1/local/tests", ""))
		if w.Code != http.StatusBadGateway {
			t.Fatal("unexpected foreign/disabled records accepted", w.Code, w.Body.String())
		}
	}
}

func TestLocalExecutionPageOnlyOwnProtectedEvidence(t *testing.T) {
	for _, body := range []string{
		`{"permission":{"node_id":"own","enabled":true,"version":1},"executions":[{"id":"x","node_id":"own","task_id":"t","run_id":"r","checks":[{"name":"check"}]}]}`,
		`{"permission":{"node_id":"own","enabled":true,"version":1},"executions":[{"id":"x","node_id":"foreign","task_id":"t","run_id":"r","checks":[{"name":"check"}]}]}`,
		`{"permission":{"node_id":"own","enabled":true,"version":1},"executions":[{"id":"x","node_id":"own","task_id":"t","run_id":"r","checks":[{"name":"check","output":"not authorized"}]}]}`,
		`{"permission":{"node_id":"own","enabled":false,"version":2},"executions":[{"id":"x","node_id":"own","task_id":"t","run_id":"r","checks":[{"name":"check"}]}]}`,
	} {
		calls := 0
		h := (&Server{ExpectedNodeID: "own", API: clientFunc(func(_ context.Context, method, path, key string, _ any) (json.RawMessage, error) {
			calls++
			if path != "/api/v1/runner/test-executions" || method != "GET" || key != "" {
				t.Fatal("wrong route", method, path, key)
			}
			return []byte(body), nil
		})}).Handler()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, localRequest("GET", "/api/v1/local/test-executions", ""))
		want := http.StatusBadGateway
		if !strings.Contains(body, "foreign") && !strings.Contains(body, "not authorized") && !strings.Contains(body, `"enabled":false`) {
			want = http.StatusOK
		}
		if w.Code != want || calls != 1 {
			t.Fatal(w.Code, w.Body.String(), calls, want)
		}
		w = httptest.NewRecorder()
		h.ServeHTTP(w, localRequest("GET", "/api/v1/local/test-executions?after=invalid", ""))
		if w.Code != http.StatusBadRequest || calls != 1 {
			t.Fatal(w.Code, calls)
		}
	}
}
