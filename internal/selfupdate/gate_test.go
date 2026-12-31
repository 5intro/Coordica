package selfupdate

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAdmissionGateBlocksUntilReadyAndAfterFreeze(t *testing.T) {
	g := NewAdmissionGate()
	h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	request := func(method, path string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code
	}
	if request("POST", "/api/v1/tasks") != 503 || request("GET", "/healthz") != 200 {
		t.Fatal("startup gate leaked")
	}
	g.Open()
	if request("POST", "/api/v1/tasks") != 200 {
		t.Fatal("active gate still blocked")
	}
	if err := g.Freeze(t.Context(), func() error { return errors.New("run not stopped") }); err == nil {
		t.Fatal("unsafe freeze accepted")
	}
	if request("POST", "/api/v1/tasks") != 200 {
		t.Fatal("failed freeze did not reopen")
	}
	done, ok := g.Enter()
	if !ok {
		t.Fatal("cannot enter")
	}
	release := make(chan struct{})
	go func() { <-release; done() }()
	checked := make(chan struct{})
	finished := make(chan error, 1)
	go func() { finished <- g.Freeze(t.Context(), func() error { close(checked); return nil }) }()
	select {
	case <-checked:
		t.Fatal("checked while execution active")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if request("POST", "/api/v1/tasks") != 503 {
		t.Fatal("post-freeze mutation admitted")
	}
}
func TestAdmissionGateReadOnlyStreamEndsAtFreeze(t *testing.T) {
	g := NewAdmissionGate()
	g.Open()
	started, stopped := make(chan struct{}), make(chan struct{})
	h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(stopped) }))
	go h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/leader/activity/stream", nil))
	<-started
	if err := g.Freeze(t.Context(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("read-only stream did not stop")
	}
}
