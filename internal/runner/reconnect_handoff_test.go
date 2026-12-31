package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestReconnectWaitsForOriginalHandoffBeforeNewClaim(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	completed, presence, claimed := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.URL.Path {
		case "/api/v1/runs/run_test/complete":
			completed++
			if req.Header.Get("Idempotency-Key") != testRecord().Key {
				t.Error("original completion key changed")
			}
			if completed < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				respond(w, domain.Problem{Code: "temporarily_unavailable"})
				return
			}
			respond(w, domain.Run{ID: "run_test", Generation: 7, State: "succeeded", Quiescent: true})
		case "/api/v1/runner/presence":
			presence++
			respond(w, nil)
		case "/api/v1/runner/claim":
			if completed != 3 || presence == 0 {
				t.Error("new work before confirmed original handoff")
			}
			claimed++
			respond(w, nil)
			cancel()
		default:
			t.Errorf("unexpected request %s", req.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	r := testRunner(t, server)
	r.config.PollInterval = 10 * time.Millisecond
	record := testRecord()
	record.Acknowledged = false
	if err := writePrivateJSON(r.spoolPath("run_test"), record); err != nil {
		t.Fatal(err)
	}
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if completed != 3 || presence < 2 || claimed != 1 {
		t.Fatalf("completion=%d presence=%d claim=%d", completed, presence, claimed)
	}
}
