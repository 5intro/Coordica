package selfupdate

import (
	"encoding/json"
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

func TestRestartReceiptReadableThroughFrozenConsole(t *testing.T) {
	for _, role := range []string{"serve", "runner"} {
		t.Run(role, func(t *testing.T) {
			g := NewAdmissionGate()
			m := &Manager{ctx: t.Context(), status: Status{State: "activating", Offer: &Offer{ID: "original"}}}
			h := g.Wrap(http.HandlerFunc(m.HTTP))
			request := func(method, path string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
				return w
			}
			const path = "/api/v1/local/update"
			if request("GET", path).Code != http.StatusServiceUnavailable {
				t.Fatal("update status exposed before startup permit")
			}
			g.Open()
			done := make(chan error, 1)
			go func() {
				// Runner announces inside Freeze. Center announces just after it.
				err := g.Freeze(t.Context(), func() error {
					if role == "runner" {
						m.MarkRestarting("original")
					}
					return nil
				})
				if err == nil && role == "serve" {
					m.MarkRestarting("original")
				}
				done <- err
			}()
			deadline := time.Now().Add(time.Second)
			for {
				w := request("GET", path)
				var status Status
				if time.Now().After(deadline) {
					t.Fatalf("restart confirmation not observable before shutdown, HTTP %d", w.Code)
				}
				if w.Code == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &status) == nil && status.RestartConfirmed {
					if status.Offer == nil || status.Offer.ID != "original" {
						t.Fatal("restart receipt did not identify the original offer")
					}
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if request("POST", path+"/install").Code != 503 || request("GET", path+"/check").Code != 503 || request("GET", "/api/v1/local/state").Code != 503 {
				t.Fatal("other admissions reopened during shutdown")
			}
		})
	}
}
