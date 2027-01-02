package app

import (
	"coordica/internal/domain"
	"coordica/internal/store"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDispatchDiagnosticsAgreeWithClaimAndPreserveReadOnlyScope(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	other := f.recoveryNode(t, "unrelated", 1)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if err := tx.Get("node", f.node.NodeID, &n); err != nil {
			return err
		}
		n.Platform = "windows/amd64"
		if err := tx.Put("node", n.ID, n); err != nil {
			return err
		}
		var task domain.Task
		if err := tx.Get("task", f.task.ID, &task); err != nil {
			return err
		}
		task.DevelopmentNodeID = n.ID
		task.State = "ready"
		task.DeliveryOutcome = &domain.DeliveryOutcomeStatus{Outcome: "partial", Holding: true, OriginalNodeID: n.ID}
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Ready: true, Code: "ready"}}}
	if err := f.s.ReportNodePresence(ctx, f.node, req); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReportNodePresence(ctx, other, domain.ClaimRequest{Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	look := func(want string) {
		t.Helper()
		v := f.snapshot(t)
		var got string
		for _, r := range v.DispatchDiagnostics.Tasks[f.task.ID] {
			if r.NodeID == f.node.NodeID {
				got = r.Code
			}
		}
		if got != want {
			t.Fatalf("task assessment got %q want %q: %+v", got, want, v.DispatchDiagnostics)
		}
		for _, node := range v.DispatchDiagnostics.Nodes {
			if node.NodeID == f.node.NodeID {
				wantCount := 0
				if want == "eligible" {
					wantCount = 1
				}
				if node.Implementable != wantCount {
					t.Fatalf("wrong count: %+v", node)
				}
			}
		}
		n, err := f.s.NodeSnapshot(ctx, f.node)
		if err != nil {
			t.Fatal(err)
		}
		if len(n.DispatchDiagnostics.TaskAssessments) != 0 || len(n.Tasks) != 0 || len(n.Runs) != 0 {
			t.Fatal("unclaimed task leaked")
		}
		b, _ := json.Marshal(n.DispatchDiagnostics)
		if strings.Contains(string(b), f.task.ID) || strings.Contains(string(b), other.NodeID) {
			t.Fatal("private task or host identity leaked")
		}
		wantCount := 0
		if want == "eligible" {
			wantCount = 1
		}
		if n.DispatchDiagnostics.Status.Implementable != wantCount {
			t.Fatalf("runner disagrees: %+v", n.DispatchDiagnostics)
		}
	}
	look("delivery_held")
	look("delivery_held")
	b, e := f.s.Claim(ctx, f.node, "held", req, strings.Repeat("a", 40))
	if e != nil || string(b) != "null" {
		t.Fatal("partial delivery was claimable", string(b), e)
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if err := tx.Get("task", f.task.ID, &task); err != nil {
			return err
		}
		task.DeliveryOutcome = nil
		task.HoldReason = ""
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	look("eligible")
	look("eligible")
	if v := f.snapshot(t); len(v.Runs) != 0 || v.Tasks[0].Generation != 0 {
		t.Fatal("read created work")
	}
	f.now = f.now.Add(31 * time.Second)
	look("offline")
	if err := f.s.ReportNodePresence(ctx, f.node, req); err != nil {
		t.Fatal(err)
	}
	look("eligible")
	b, e = f.s.Claim(ctx, f.node, "now-eligible", req, strings.Repeat("a", 40))
	assigned := decodeTest[*domain.Assignment](t, b, e)
	if assigned == nil || assigned.Task.ID != f.task.ID || assigned.Run.NodeID != f.node.NodeID {
		t.Fatal("projection disagreed with claim", assigned)
	}
	v := f.snapshot(t)
	if len(v.Runs) != 1 {
		t.Fatal("claim was not exactly once")
	}
	for _, a := range v.DispatchDiagnostics.Tasks[f.task.ID] {
		if a.NodeID == f.node.NodeID && a.Code != "active_run" {
			t.Fatal(a)
		}
	}
}

func TestDispatchDiagnosticsDependencyAndBudgetGates(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex")}
	if err := f.s.ReportNodePresence(ctx, f.node, req); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if err := tx.Get("task", f.task.ID, &task); err != nil {
			return err
		}
		dep := domain.Task{ID: "dep", State: "draft"}
		if err := tx.Put("task", dep.ID, dep); err != nil {
			return err
		}
		task.Dependencies = []string{dep.ID}
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.snapshot(t).DispatchDiagnostics.Tasks[f.task.ID][0].Code; got != "dependency_pending" {
		t.Fatal(got)
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if err := tx.Get("task", f.task.ID, &task); err != nil {
			return err
		}
		task.Dependencies = nil
		task.UsedSeconds = task.BudgetSeconds
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.snapshot(t).DispatchDiagnostics.Tasks[f.task.ID][0].Code; got != "budget" {
		t.Fatal(got)
	}
	b, e := f.s.Claim(ctx, f.node, "budget", req, strings.Repeat("a", 40))
	if e != nil || string(b) != "null" {
		t.Fatal("budget exceeded", string(b), e)
	}
}

func TestIntegratorRecoversFirstPreclaimOnLiveGitBaseline(t *testing.T) {
	f := newITFixture(t)
	ctx := t.Context()
	task := f.snapshot(t).Tasks[0]
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if err := tx.Get("node", f.node.NodeID, &n); err != nil {
			return err
		}
		n.Platform = "windows/amd64"
		if err := tx.Put("node", n.ID, n); err != nil {
			return err
		}
		settings, err := automation(tx)
		if err != nil {
			return err
		}
		settings.Enabled = true
		if err := tx.Put("automation", "current", settings); err != nil {
			return err
		}
		task.DevelopmentNodeID = n.ID
		task.HoldReason = "execution_preflight_failed"
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Ready: true, Code: "ready"}}}
	if err := f.s.ReportNodePresence(ctx, f.node, req); err != nil {
		t.Fatal(err)
	}
	if got := f.snapshot(t).DispatchDiagnostics.Tasks[task.ID][0].Code; got != "eligible" {
		t.Fatal(got)
	}
	raw, err := f.w.Claim(ctx, f.node, "recovered-live", req)
	got := itDecode[*domain.Assignment](t, raw, err)
	if got == nil || got.Run.Base != string(f.b) || got.Run.Generation != 1 || got.Task.HoldReason != "" {
		t.Fatal(got)
	}
	raw, err = f.w.Claim(ctx, f.node, "recovered-live", req)
	replay := itDecode[*domain.Assignment](t, raw, err)
	if replay == nil || replay.Run.ID != got.Run.ID || len(f.snapshot(t).Runs) != 1 {
		t.Fatal("duplicate or changed claim", replay)
	}
}
