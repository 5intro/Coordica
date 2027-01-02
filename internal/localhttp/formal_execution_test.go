package localhttp

import (
	"context"
	"coordica/internal/agent"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeFormal struct{ calls int }

func (f *fakeFormal) FormalDiagnosticStatus() agent.FormalDiagnosticView {
	return agent.FormalDiagnosticView{State: "running"}
}
func (f *fakeFormal) RequestFormalDiagnostic(_ context.Context, role, model, effort string) (agent.FormalExecutionReport, error) {
	f.calls++
	return agent.FormalExecutionReport{}, nil
}
func TestFormalDiagnosticLocalOperatorOnly(t *testing.T) {
	f := &fakeFormal{}
	h := Guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { FormalExecution(f, w, r) }))
	for _, tc := range []struct {
		peer, origin, header, body string
		code                       int
	}{
		{"192.0.2.1:2222", "", "1", `{"role":"implement"}`, 403},
		{"127.0.0.1:2222", "https://other.invalid", "1", `{"role":"implement"}`, 403},
		{"127.0.0.1:2222", "", "", `{"role":"implement"}`, 403},
		{"127.0.0.1:2222", "", "1", `{"role":"implement","prompt":"unexpected"}`, 400},
		{"127.0.0.1:2222", "", "1", `{"role":"implement"}`, 202},
	} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/local/formal-execution", strings.NewReader(tc.body))
		r.RemoteAddr = tc.peer
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Coordica-Local", tc.header)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("status %d wanted %d: %s", w.Code, tc.code, w.Body.String())
		}
	}
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
}
