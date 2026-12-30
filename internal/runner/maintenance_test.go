package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunnerMaintenanceWaitsForOriginalClaimBoundary(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	var claims atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v1/runner/presence":
			respond(w, map[string]any{})
		case "/api/v1/runner/claim":
			if claims.Add(1) == 1 {
				close(arrived)
				<-release
			}
			respond(w, nil)
		default:
			t.Error("unexpected call", req.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	r := testRunner(t, server)
	r.config.PollInterval = time.Second
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	running := make(chan error, 1)
	go func() { running <- r.Run(ctx) }()
	select {
	case <-arrived:
	case <-ctx.Done():
		t.Fatal("claim not observed")
	}
	committed, result := make(chan struct{}), make(chan error, 1)
	go func() { result <- r.RequestMaintenance(ctx, func() error { close(committed); return nil }) }()
	select {
	case <-committed:
		t.Fatal("maintenance overtook claim")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("maintenance never acknowledged")
	}
	if err := <-running; err != nil {
		t.Fatal(err)
	}
	if claims.Load() != 1 {
		t.Fatal("new claim after maintenance", claims.Load())
	}
	if _, err := os.Stat(filepath.Join(r.config.DataDir, "claim.json")); !os.IsNotExist(err) {
		t.Fatal("claim not reconciled", err)
	}
}
func TestRunnerMaintenanceRequiresAllStopAndDeliveryEvidence(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	r := testRunner(t, server)
	if err := r.maintenanceReady(); err != nil {
		t.Fatal(err)
	}
	r.active["original-run"] = true
	if err := r.maintenanceReady(); err == nil {
		t.Fatal("active run accepted")
	}
	delete(r.active, "original-run")
	for _, name := range []string{"claim.json", DSHWorkbenchResumeMarker, "spool/unresolved.json", "spool/.pending"} {
		path := filepath.Join(r.config.DataDir, filepath.FromSlash(name))
		if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		req := maintenanceRequest{ctx: t.Context(), commit: func() error { t.Fatal("unresolved receipt entered maintenance"); return nil }, result: make(chan error, 1)}
		if r.decideMaintenance(req) || <-req.result == nil {
			t.Fatalf("ignored %s", name)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.maintenanceReady(); err != nil {
		t.Fatal(err)
	}
}
