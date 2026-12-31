package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWorkShareDirectedDispatch(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	// Register another host with exactly the same display name.
	other := f.recoveryNode(t, "Node", 1)
	caps := recoveryCapabilities("codex")
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "share", domain.WorkShareCreateRequest{Title: "主责开发"})
	share := decodeTest[domain.WorkShare](t, raw, err)
	if f.recoveryClaim(t, other, "wrong-unassigned", caps) != nil {
		t.Fatal("unassigned task claimed")
	}
	raw, err = f.s.BindTaskWorkShare(ctx, f.owner, "bind task", f.task.ID, domain.TaskWorkShareRequest{ExpectedVersion: f.task.Version, WorkShareID: share.ID, Reason: "计划归属"})
	task := decodeTest[domain.Task](t, raw, err)
	if f.recoveryClaim(t, f.node, "unbound", caps) != nil {
		t.Fatal("unbound work claimed")
	}
	raw, err = f.s.BindWorkShare(ctx, f.owner, "assign", share.ID, domain.WorkShareBindRequest{ExpectedVersion: share.Version, NodeID: f.node.NodeID, Reason: "确认节点"})
	share = decodeTest[domain.WorkShare](t, raw, err)
	if f.recoveryClaim(t, other, "wrong same name", caps) != nil {
		t.Fatal("same name stole work")
	}
	raw, err = f.s.CreateTask(ctx, f.owner, "child", domain.Task{Title: "Child", Description: "Child", Acceptance: "Test", AllowedPaths: []string{"src/child"}, Tool: "codex", ParentTaskID: task.ID, MaxRunSeconds: 60})
	child := decodeTest[domain.Task](t, raw, err)
	if child.WorkShareID != share.ID {
		t.Fatal("did not inherit")
	}
	if _, err = f.s.BindWorkShare(ctx, other, "forged", share.ID, domain.WorkShareBindRequest{ExpectedVersion: share.Version, NodeID: other.NodeID, Reason: "forged"}); err == nil {
		t.Fatal("node impersonated owner")
	}
	var wg sync.WaitGroup
	claims := make([]*domain.Assignment, 2)
	errors := make([]error, 2)
	for i := range claims {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			actor := f.node
			if i == 1 {
				actor = other
			}
			b, e := f.s.Claim(ctx, actor, "race", domain.ClaimRequest{Capabilities: caps}, strings.Repeat("a", 40))
			errors[i] = e
			if e == nil {
				claims[i] = decodeTest[*domain.Assignment](t, b, e)
			}
		}(i)
	}
	wg.Wait()
	if errors[0] != nil || errors[1] != nil || claims[0] == nil || claims[1] != nil || claims[0].Task.ID != task.ID {
		t.Fatalf("bad claim %#v %#v", claims, errors)
	}
	if _, err = f.s.BindWorkShare(ctx, f.owner, "unsafe reassign", share.ID, domain.WorkShareBindRequest{ExpectedVersion: share.Version, NodeID: other.NodeID, Reason: "转派"}); err == nil {
		t.Fatal("active work reassigned")
	}
	f.expireRecoveryRun(t, claims[0].Run)
	if f.recoveryClaim(t, other, "after lost", caps) != nil {
		t.Fatal("lost task stolen")
	}
	f.confirmRecoveryStop(t, claims[0].Run.ID, "confirmed stop")
	db, e := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	f.s = New(db, f.s.Dir)
	f.s.Now = func() time.Time { return f.now }
	if f.recoveryClaim(t, other, "after reopen", caps) != nil {
		t.Fatal("persisted binding lost")
	}
	if _, err = f.s.RevokeNode(ctx, f.owner, "revoke", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	if f.recoveryClaim(t, other, "after revoke", caps) != nil {
		t.Fatal("revoked binding silently reallocated")
	}
}

func TestWorkShareLeaderProposalRequiresConfirmation(t *testing.T) {
	f, d, result := planningFixture(t, true)
	result.Tasks[0].WorkShareTitle = "份额一"
	result.Tasks[0].ProposedNodeID = f.node.NodeID
	scheduleTest(t, f, d, "share-plan")
	worker := &PlanningWorker{Service: f.s, Executor: resultExecutor(result)}
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	snap := f.snapshot(t)
	if len(snap.WorkShares) != 1 || snap.WorkShares[0].Confirmed || len(snap.Tasks) != 2 || snap.Tasks[1].DispatchWaitReason != "unconfirmed_share" {
		t.Fatalf("invalid proposal %+v", snap)
	}
	if f.recoveryClaim(t, f.node, "proposal not confirmed", recoveryCapabilities("codex")) != nil {
		t.Fatal("leader proposal granted authority")
	}
	share := snap.WorkShares[0]
	raw, err := f.s.BindWorkShare(context.Background(), f.owner, "approve share", share.ID, domain.WorkShareBindRequest{ExpectedVersion: share.Version, NodeID: f.node.NodeID, Reason: "Owner 确认"})
	updated := decodeTest[domain.WorkShare](t, raw, err)
	if !updated.Confirmed || len(updated.Handoffs) != 1 {
		t.Fatal("missing audit handoff")
	}
	raw, err = f.s.Claim(context.Background(), f.node, "confirmed share", domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), AssignmentContextVersion: domain.AssignmentContextVersion}, strings.Repeat("a", 40))
	if a := decodeTest[*domain.Assignment](t, raw, err); a == nil || a.Task.WorkShareID != share.ID {
		t.Fatal("confirmed share cannot claim")
	}
}

func TestWorkShareWaitingDiagnosticsAndCompletedHandoff(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	other := f.recoveryNode(t, "other", 1)
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "one", domain.WorkShareCreateRequest{Title: "One", NodeID: f.node.NodeID})
	share := decodeTest[domain.WorkShare](t, raw, err)
	raw, err = f.s.CreateWorkShare(ctx, f.owner, "two", domain.WorkShareCreateRequest{Title: "Two"})
	unbound := decodeTest[domain.WorkShare](t, raw, err)
	// More work shares than eligible nodes; unbound work must not be consumed.
	raw, err = f.s.CreateWorkShare(ctx, f.owner, "three", domain.WorkShareCreateRequest{Title: "Three"})
	_ = decodeTest[domain.WorkShare](t, raw, err)
	raw, err = f.s.BindTaskWorkShare(ctx, f.owner, "assign parent", f.task.ID, domain.TaskWorkShareRequest{ExpectedVersion: f.task.Version, WorkShareID: share.ID, Reason: "Owner"})
	parent := decodeTest[domain.Task](t, raw, err)
	for _, tc := range []struct {
		title, share string
		deps         []string
	}{
		{"dependent", share.ID, []string{parent.ID}}, {"unbound", unbound.ID, nil},
	} {
		raw, err = f.s.CreateTask(ctx, f.owner, tc.title, domain.Task{Title: tc.title, Description: "Change " + tc.title, Acceptance: "Test", AllowedPaths: []string{"src/" + tc.title}, Tool: "codex", WorkShareID: tc.share, Dependencies: tc.deps, MaxRunSeconds: 60})
		draft := decodeTest[domain.Task](t, raw, err)
		raw, err = f.s.TaskAction(ctx, f.owner, tc.title+" approve", draft.ID, "approve", domain.VersionRequest{ExpectedVersion: draft.Version})
		_ = decodeTest[domain.Task](t, raw, err)
	}
	inspect := func(title, want string) {
		t.Helper()
		for _, task := range f.snapshot(t).Tasks {
			if task.Title == title {
				if task.DispatchWaitReason != want {
					t.Fatalf("%s: want %s got %s", title, want, task.DispatchWaitReason)
				}
				return
			}
		}
		t.Fatal("missing " + title)
	}
	if err = f.s.ReportNodePresence(ctx, f.node, domain.ClaimRequest{Capabilities: recoveryCapabilities("dsh")}); err != nil {
		t.Fatal(err)
	}
	inspect("dependent", "incompatible_node")
	f.now = f.now.Add(time.Minute)
	inspect("dependent", "offline_node")
	if err = f.s.ReportNodePresence(ctx, f.node, domain.ClaimRequest{Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	inspect("dependent", "dependency_pending")
	inspect("unbound", "unbound_node")
	raw, err = f.s.BindWorkShare(ctx, f.owner, "move", share.ID, domain.WorkShareBindRequest{ExpectedVersion: share.Version, NodeID: other.NodeID, Reason: "manual handoff"})
	moved := decodeTest[domain.WorkShare](t, raw, err)
	if moved.Handoffs[0].FromNodeID != f.node.NodeID || moved.Handoffs[0].ToNodeID != other.NodeID || moved.Handoffs[0].State != "confirmed_stopped" {
		t.Fatalf("bad handoff %+v", moved.Handoffs)
	}
	if f.recoveryClaim(t, f.node, "old owner", recoveryCapabilities("codex")) != nil {
		t.Fatal("old owner stole reassigned work")
	}
	if a := f.recoveryClaim(t, other, "new owner", recoveryCapabilities("codex")); a == nil || a.Task.ID != parent.ID {
		t.Fatal("new owner did not receive root task")
	}
}

func TestWorkShareIntegratorUsesSelectedModelForGitPreflight(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	snap := f.snapshot(t)
	settings := snap.Automation
	settings.DevelopmentModel = "fixture-custom-model"
	if _, err := f.s.ConfigureAutomation(ctx, f.owner, "desired", domain.AutomationRequest{ExpectedVersion: settings.Version, Settings: settings}); err != nil {
		t.Fatal(err)
	}
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "share", domain.WorkShareCreateRequest{Title: "Directed", NodeID: f.node.NodeID})
	share := decodeTest[domain.WorkShare](t, raw, err)
	task := snap.Tasks[0]
	raw, err = f.s.BindTaskWorkShare(ctx, f.owner, "bind", task.ID, domain.TaskWorkShareRequest{ExpectedVersion: task.Version, WorkShareID: share.ID, Reason: "Owner"})
	_ = decodeTest[domain.Task](t, raw, err)
	cap := recoveryCapabilities("codex")[0]
	cap.ModelDiscovery = "reported"
	cap.Models = []domain.ModelOption{{ID: "fixture-custom-model"}}
	raw, err = f.w.Claim(ctx, f.node, "claim", domain.ClaimRequest{Capabilities: []domain.Capability{cap}})
	a := decodeTest[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Model != "fixture-custom-model" || a.Run.Base != string(f.b) {
		t.Fatalf("selected model preflight failed %+v", a)
	}
}
