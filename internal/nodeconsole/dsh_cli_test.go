package nodeconsole

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"coordica/internal/domain"
)

type localDSHFixture struct {
	writes int
	path   string
}

func (f *localDSHFixture) DSHCLIStatus() domain.LocalDSHCLIStatus {
	return domain.LocalDSHCLIStatus{Override: f.path, Status: "ready", CanConfigure: true}
}
func (f *localDSHFixture) RequestDSHCLIChange(_ context.Context, path string) (domain.LocalDSHCLIStatus, error) {
	f.writes++
	f.path = path
	return f.DSHCLIStatus(), nil
}
func TestDSHCLIOnlyLocalExplicitSettings(t *testing.T) {
	f := &localDSHFixture{}
	h := (&Server{DSHCLI: f}).Handler()
	const path = "/api/v1/local/dsh-cli"
	for _, body := range []string{`{}`, `{"executable":null}`, `{"Executable":""}`, `{"executable":"one","executable":"two"}`, `{"executable":"","node_id":"other"}`} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, localRequest("POST", path, body))
		if w.Code != http.StatusBadRequest {
			t.Fatal(body, w.Code)
		}
	}
	for _, origin := range []string{"http://foreign.invalid", ""} {
		req := localRequest("POST", path, `{"executable":""}`)
		req.Header.Set("Origin", origin)
		req.Header.Del("X-Coordica-Local")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatal("cross origin accepted", w.Code)
		}
	}
	req := localRequest("POST", path, `{"executable":""}`)
	req.RemoteAddr = "192.0.2.10:1010"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatal("remote accepted", w.Code)
	}
	if f.writes != 0 {
		t.Fatal("rejected requests changed settings")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, localRequest("POST", path, `{"executable":"C:\\DSH CLI\\dsh.cmd"}`))
	if w.Code != http.StatusOK || f.writes != 1 || f.path != `C:\DSH CLI\dsh.cmd` {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, localRequest("GET", path, ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "DSH CLI") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("local path not returned")
	}
}
