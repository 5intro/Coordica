package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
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

func TestReconnectStartupWaitsForOriginalRunAndOwnerStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	record := testRecord()
	record.Request = nil // interrupted before the process handoff was written
	record.Assignment.Run.TaskID = "task_original"
	var mu sync.Mutex
	var reads, completions, claims int
	var confirmed bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		run := record.Assignment.Run
		switch req.URL.Path {
		case "/api/v1/runs/run_test":
			reads++
			if reads == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			run.State = "lost"
			if completions == 1 {
				run.State, run.Quiescent = "stopped", true
				confirmed = true
			}
			respond(w, run)
		case "/api/v1/runs/run_test/complete":
			var in domain.CompleteRequest
			if err := json.NewDecoder(req.Body).Decode(&in); err != nil || in.Quiescent || in.Status != "stopped" ||
				in.Generation != run.Generation || reads < 2 {
				t.Error("restart invented a stop or reported before reconciling")
			}
			completions++
			run.State = "lost"
			respond(w, run)
		case "/api/v1/runner/presence":
			respond(w, nil)
		case "/api/v1/runner/claim":
			claims++
			if !confirmed {
				t.Error("claim before original stop confirmation")
			}
			respond(w, nil)
			cancel()
		default:
			t.Error("unexpected route", req.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	r := testRunner(t, server)
	r.config.Capacity = 1
	r.config.PollInterval = 10 * time.Millisecond
	r.OnEvent = func(Event) {}
	if err := writePrivateJSON(r.spoolPath("run_test"), record); err != nil {
		t.Fatal(err)
	}
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !confirmed || completions != 1 || claims != 1 {
		t.Fatalf("reads=%d completions=%d claims=%d confirmed=%v", reads, completions, claims, confirmed)
	}
	if _, err := os.Stat(r.spoolPath("run_test")); !os.IsNotExist(err) {
		t.Fatal("confirmed stop not reconciled")
	}
}

func TestReconnectRejectsForeignStopAndRevokedRegistration(t *testing.T) {
	for _, mode := range []string{"run", "generation", "node", "task", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			record := uncertainRecord()
			record.Assignment.Run.TaskID = "task_original"
			var reads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != "GET" || req.URL.Path != "/api/v1/runs/run_test" || reads.Add(1) != 1 {
					t.Error("retried rejection or changed the receipt")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				run := record.Assignment.Run
				run.State, run.Quiescent = "stopped", true
				switch mode {
				case "run":
					run.ID = "other"
				case "generation":
					run.Generation++
				case "node":
					run.NodeID = "other"
				case "task":
					run.TaskID = "other"
				case "revoked":
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				respond(w, run)
			}))
			defer server.Close()
			r := testRunner(t, server)
			path := r.spoolPath("run_test")
			if err := writePrivateJSON(path, record); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if err := r.recoverRecords(ctx); err == nil || ctx.Err() != nil {
				t.Fatal("expected a permanent reconciliation error")
			}
			var kept spool
			if err := readJSON(path, &kept); err != nil || kept.Key != record.Key || kept.Request.Quiescent || reads.Load() != 1 {
				t.Fatal("unconfirmed original stop evidence lost")
			}
		})
	}
}

func TestReconnectShutdownDuringOfflineRecoveryKeepsReceipt(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	r := testRunner(t, server)
	server.Close() // Runner restarted before its Center.
	record := testRecord()
	record.Request = nil
	path := r.spoolPath(record.Assignment.Run.ID)
	if err := writePrivateJSON(path, record); err != nil {
		t.Fatal(err)
	}
	if pending, err := r.hasUnsettledHandoff(); err != nil || !pending {
		t.Fatal("an inactive record with no completion allowed new claims", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var waiting bool
	r.OnEvent = func(e Event) {
		if e.Kind == "recovery.waiting" && e.RunID == record.Assignment.Run.ID {
			waiting = true
			cancel()
		}
	}
	if err := r.Run(ctx); err != nil || !waiting {
		t.Fatal("offline recovery did not stop cleanly", err)
	}
	var kept spool
	if err := readJSON(path, &kept); err != nil || kept.Key != record.Key || kept.Request != nil || r.maintenanceReady() == nil {
		t.Fatal("offline shutdown discarded the receipt or invented a terminal handoff", err)
	}
}

func TestReconnectPairingCannotReplaceOwnerOfPendingWork(t *testing.T) {
	for _, name := range []string{"claim.json", "spool/run.json"} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("new pairing consumed with old work pending")
				respond(w, domain.RegisterResponse{NodeID: "new", Token: "new-token"})
			}))
			defer server.Close()
			r := testRunner(t, server)
			prior := r.Config()
			if err := writePrivateJSON(filepath.Join(prior.DataDir, "runner.json"), prior); err != nil {
				t.Fatal(err)
			}
			if err := writePrivateJSON(filepath.Join(prior.DataDir, filepath.FromSlash(name)), testRecord()); err != nil {
				t.Fatal(err)
			}
			r.config.NodeID, r.config.Token = "", ""
			if err := r.Register(t.Context(), "next"); err == nil {
				t.Fatal("overwrote old registration")
			}
			if got, err := Load(prior.DataDir); err != nil || got.NodeID != prior.NodeID || got.Token != prior.Token {
				t.Fatal("old registration was not preserved")
			}
		})
	}
}

func TestReconnectWorkerFinishesDuringPresence(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var r *Runner
	var claims, completions, presences atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v1/runner/presence":
			if presences.Add(1) == 1 {
				// A worker finishes on the other slot while presence is in flight.
				// Its completion is durable but the response was lost.
				if err := writePrivateJSON(r.spoolPath("run_test"), testRecord()); err != nil {
					t.Error(err)
				}
				r.mu.Lock()
				delete(r.active, "run_test")
				r.mu.Unlock()
			}
			respond(w, nil)
		case "/api/v1/runs/run_test/complete":
			if req.Header.Get("Idempotency-Key") != testRecord().Key {
				t.Error("original handoff changed")
			}
			completions.Add(1)
			respond(w, domain.Run{ID: "run_test", NodeID: "node_test", Generation: 7, State: "succeeded", Quiescent: true})
		case "/api/v1/runner/claim":
			claims.Add(1)
			if completions.Load() != 1 {
				t.Error("new claim overtook the worker's unacknowledged handoff")
			}
			respond(w, nil)
			cancel()
		default:
			t.Error("unexpected route", req.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	r = testRunner(t, server)
	r.config.PollInterval = 10 * time.Millisecond
	r.OnEvent = func(Event) {}
	r.active["run_test"] = true
	if err := r.Run(ctx); err != nil || claims.Load() != 1 || completions.Load() != 1 {
		t.Fatalf("claims=%d completions=%d: %v", claims.Load(), completions.Load(), err)
	}
}
