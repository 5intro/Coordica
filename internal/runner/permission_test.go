package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestWatchdogStopsBeforeLeaseAndRevocation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		respond(w, domain.HeartbeatResponse{Cancel: true, Reason: "paused"})
	}))
	defer server.Close()
	r := testRunner(t, server)
	for _, leaseDuration := range []time.Duration{150 * time.Millisecond, 5 * time.Second} {
		ctx, stop := context.WithCancel(context.Background())
		now := time.Now()
		a := domain.Assignment{Run: domain.Run{ID: "run_test", Generation: 7}, HeartbeatSeconds: 1}
		end, _ := r.watchPermission(ctx, stop, a, now, now.Add(leaseDuration), now.Add(time.Minute), now)
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("local permission watchdog did not stop")
		}
		end()
		stop()
	}
}

func TestDeliveryUsesLatestConfirmedLeaseButFreezesItsWindow(t *testing.T) {
	now := time.Now()
	window := &permissionWindow{lease: now.Add(time.Second), deadline: now.Add(time.Minute), lastSuccess: now}
	initial := window.until()
	window.renew(now.Add(10*time.Second), now.Add(time.Second))
	frozen := window.until()
	if !frozen.After(initial) {
		t.Fatal("delivery reused the original pre-execution lease")
	}
	window.renew(now.Add(20*time.Second), now.Add(2*time.Second))
	if frozen != now.Add(10*time.Second) || !window.until().After(frozen) {
		t.Fatal("renewal changed the frozen value or lost the live lease")
	}
	window.deadline = now.Add(5 * time.Second)
	if window.until() != window.deadline {
		t.Fatal("lease escaped the absolute Run deadline")
	}
}

func TestWatchdogExposesActualRenewedPermission(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		respond(w, domain.HeartbeatResponse{LeaseUntil: time.Now().Add(10 * time.Second)})
	}))
	defer server.Close()
	r := testRunner(t, server)
	r.OnEvent = func(Event) {}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	now := time.Now()
	initial := now.Add(2 * time.Second)
	a := domain.Assignment{Run: domain.Run{ID: "run_test", Generation: 7}, HeartbeatSeconds: 1}
	end, until := r.watchPermission(ctx, stop, a, now, initial, now.Add(time.Minute), now)
	defer end()
	wait := time.NewTimer(1800 * time.Millisecond)
	defer wait.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if until().After(initial) {
				return
			}
		case <-wait.C:
			t.Fatal("successful heartbeat did not update the delivery permission window")
		case <-ctx.Done():
			t.Fatal("permission cancelled before successful renewal")
		}
	}
}

func TestPinnedTaskNeedsFreshPermissionBeforeLaunch(t *testing.T) {
	for _, mode := range []string{"active", "paused", "not-confirmed", "wrong-owner", "wrong-generation"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if mode == "wrong-owner" || mode == "wrong-generation" {
					t.Error("invalid claims must fail before contacting Center")
				}
				var heartbeat domain.HeartbeatRequest
				if req.Method != http.MethodPost || req.URL.Path != "/api/v1/runs/run_test/heartbeat" ||
					json.NewDecoder(req.Body).Decode(&heartbeat) != nil || heartbeat.Generation != 1 {
					t.Error("expected heartbeat for original generation")
				}
				switch mode {
				case "not-confirmed":
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
				case "paused":
					respond(w, domain.HeartbeatResponse{Cancel: true, Reason: "paused"})
				default:
					respond(w, domain.HeartbeatResponse{LeaseUntil: time.Now().Add(10 * time.Second)})
				}
			}))
			defer server.Close()
			r := testRunner(t, server)
			assignment := domain.Assignment{
				Task: domain.Task{CodexPilotNodeID: "node_original"},
				Run:  domain.Run{ID: "run_test", NodeID: "node_original", Generation: 1, Kind: "implement", Tool: "codex"},
			}
			if mode == "wrong-owner" {
				assignment.Run.NodeID = "node_other"
			}
			if mode == "wrong-generation" {
				assignment.Run.Generation++
			}
			lease, received, err := r.initialPilotPermission(context.Background(), assignment, nil)
			if mode == "active" {
				if err != nil || !lease.After(received) || received.IsZero() {
					t.Fatalf("confirmed permission: %s %s %v", lease, received, err)
				}
			} else if err == nil || !lease.IsZero() || mode == "paused" && !errors.Is(err, context.Canceled) {
				t.Fatalf("unconfirmed permission: %s %v", lease, err)
			}
		})
	}
}
