package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestEmbeddedDisabledAdmissionKeepsPresenceWithoutNewClaim(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var presence, claims atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v1/runner/presence":
			respond(w, nil)
			if presence.Add(1) == 3 {
				cancel()
			}
		case "/api/v1/runner/claim":
			claims.Add(1)
			respond(w, nil)
		default:
			t.Error("unexpected route", req.URL.Path)
		}
	}))
	defer s.Close()
	r := testRunner(t, s)
	r.config.PollInterval = 10 * time.Millisecond
	r.LocalAdmission = func(context.Context) bool { return false }
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if presence.Load() < 3 || claims.Load() != 0 {
		t.Fatalf("presence=%d claims=%d", presence.Load(), claims.Load())
	}
}
