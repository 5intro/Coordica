package app

import (
	"bytes"
	"os"
	"testing"

	"coordica/internal/domain"
)

func TestWorkShareLeaderTitleCannotSelectConfirmedPrincipal(t *testing.T) {
	for _, useID := range []bool{false, true} {
		name := "same-title"
		if useID {
			name = "explicit-ID"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			f, d, result := planningFixture(t, true)
			raw, err := f.s.CreateWorkShare(ctx, f.owner, "existing", domain.WorkShareCreateRequest{
				Title: "客户端", NodeID: f.node.NodeID,
			})
			share := decodeTest[domain.WorkShare](t, raw, err)
			if useID {
				result.Tasks[0].WorkShareID = share.ID
			} else {
				result.Tasks[0].WorkShareTitle = share.Title
			}
			scheduleTest(t, f, d, "plan")
			worker := &PlanningWorker{Service: f.s, Executor: resultExecutor(result)}
			if err := worker.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			snap := f.snapshot(t)
			if len(snap.WorkShares) != 1 || snap.WorkShares[0].ID != share.ID {
				t.Fatal("changed existing share")
			}
			a := f.claim(t, "check")
			if useID {
				if a == nil || a.Task.WorkShareID != share.ID {
					t.Fatal("could not explicitly select an existing confirmed share")
				}
			} else if a != nil || len(snap.Tasks) != 1 || len(snap.PlanningRuns) != 1 || snap.PlanningRuns[0].State != "blocked" {
				t.Fatal("a proposed title silently selected an existing confirmed principal")
			}
		})
	}
}

func TestWorkShareOwnerDecisionRetiresPendingNodeSuggestion(t *testing.T) {
	ctx := t.Context()
	f, d, result := planningFixture(t, true)
	other := f.recoveryNode(t, "Node", 1)
	result.Tasks[0].WorkShareTitle = "客户端"
	result.Tasks[0].ProposedNodeID = f.node.NodeID
	scheduleTest(t, f, d, "plan")
	worker := &PlanningWorker{Service: f.s, Executor: resultExecutor(result)}
	if err := worker.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	share := f.snapshot(t).WorkShares[0]
	if share.Confirmed || share.ProposedNodeID != f.node.NodeID {
		t.Fatal("missing pending Leader suggestion")
	}
	for _, id := range []string{other.NodeID, ""} {
		raw, err := f.s.BindWorkShare(ctx, f.owner, "choose-"+id, share.ID, domain.WorkShareBindRequest{
			ExpectedVersion: share.Version, NodeID: id, Reason: "Owner decision",
		})
		share = decodeTest[domain.WorkShare](t, raw, err)
		got := f.snapshot(t).WorkShares[0]
		if !got.Confirmed || got.NodeID != id || got.ProposedNodeID != "" || share.ProposedNodeID != "" {
			t.Fatal("stale suggestion can preselect a different node after Owner confirmation")
		}
	}
	for _, event := range f.snapshot(t).Events {
		if event.Kind == "work_share.proposed" && event.ObjectID == share.ID && event.Detail == f.node.NodeID {
			return
		}
	}
	t.Fatal("lost original proposal audit evidence")
}

func TestWorkShareCancelledMemberStillRequiresStopBeforeTransfer(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	other := f.recoveryNode(t, "Node", 1)
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "create", domain.WorkShareCreateRequest{Title: "开发", NodeID: f.node.NodeID})
	sh := decodeTest[domain.WorkShare](t, raw, err)
	if _, err = f.s.BindTaskWorkShare(ctx, f.owner, "bind", f.task.ID, domain.TaskWorkShareRequest{
		ExpectedVersion: f.task.Version, WorkShareID: sh.ID, Reason: "Owner",
	}); err != nil {
		t.Fatal(err)
	}
	a := f.claim(t, "initial")
	if a == nil {
		t.Fatal("expected original assignment")
	}
	current := f.snapshot(t).Tasks[0]
	if _, err = f.s.TaskAction(ctx, f.owner, "cancel", current.ID, "cancel", domain.VersionRequest{ExpectedVersion: current.Version}); err != nil {
		t.Fatal(err)
	}
	transfer := domain.WorkShareBindRequest{ExpectedVersion: sh.Version, NodeID: other.NodeID, Reason: "transfer"}
	for _, state := range []string{"cancel_requested", "lost"} {
		if state == "lost" {
			f.expireRecoveryRun(t, a.Run)
		}
		if r := recoveryRun(t, f.snapshot(t), a.Run.ID); r.State != state || r.Quiescent {
			t.Fatalf("expected unresolved %s, got %s", state, r.State)
		}
		_, err = f.s.BindWorkShare(ctx, f.owner, "move", sh.ID, transfer)
		if err == nil {
			t.Fatalf("recorded confirmed_stopped while original Run was %s", state)
		}
		if got := f.snapshot(t).WorkShares[0]; got.Version != sh.Version || len(got.Handoffs) != 0 || got.NodeID != sh.NodeID {
			t.Fatal("rejected move changed the original binding")
		}
	}
	f.confirmRecoveryStop(t, a.Run.ID, "confirmed")
	raw, err = f.s.BindWorkShare(ctx, f.owner, "move", sh.ID, transfer)
	moved := decodeTest[domain.WorkShare](t, raw, err)
	if moved.NodeID != other.NodeID || len(moved.Handoffs) != 1 || moved.Handoffs[0].State != "confirmed_stopped" {
		t.Fatal("confirmed stop did not permit the transfer")
	}
	if f.recoveryClaim(t, other, "after", recoveryCapabilities("codex")) != nil {
		t.Fatal("cancelled task reopened")
	}
}

func TestWorkShareReplayPrecedesUnrelatedGitFetch(t *testing.T) {
	ctx := t.Context()
	f := newITFixture(t)
	task := f.snapshot(t).Tasks[0]
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "share", domain.WorkShareCreateRequest{Title: "开发", NodeID: f.node.NodeID})
	share := decodeTest[domain.WorkShare](t, raw, err)
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex")}
	empty, err := f.w.Claim(ctx, f.node, "early", req)
	if err != nil || string(empty) != "null" {
		t.Fatal("unassigned task claimed", err)
	}
	if _, err = f.s.BindTaskWorkShare(ctx, f.owner, "bind", task.ID, domain.TaskWorkShareRequest{
		ExpectedVersion: task.Version, WorkShareID: share.ID, Reason: "Owner",
	}); err != nil {
		t.Fatal(err)
	}
	original, err := f.w.Claim(ctx, f.node, "original", req)
	a := decodeTest[*domain.Assignment](t, original, err)
	if a == nil || a.Task.ID != task.ID {
		t.Fatal("missing assignment")
	}
	raw, err = f.s.CreateTask(ctx, f.owner, "another", domain.Task{
		Title: "Another", Description: "More work", Acceptance: "Test", Tool: "codex",
		AllowedPaths: []string{"src/another"}, ParentTaskID: task.ID, MaxRunSeconds: 60,
	})
	child := decodeTest[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "approve another", child.ID, "approve", domain.VersionRequest{ExpectedVersion: child.Version}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.remote, f.remote+".offline"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.w.Claim(ctx, f.node, "fresh", req); err == nil {
		t.Fatal("fresh work did not require the unavailable repository")
	}
	for key, want := range map[string][]byte{"early": empty, "original": original} {
		got, err := f.w.Claim(ctx, f.node, key, req)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("receipt %q lost during unrelated Git outage: %v", key, err)
		}
	}
	if _, err := f.w.Claim(ctx, f.node, "original", domain.ClaimRequest{}); err == nil {
		t.Fatal("different payload obtained original assignment")
	}
	if _, err := f.s.RevokeNode(ctx, f.owner, "revoke", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.w.Claim(ctx, f.node, "original", req); err == nil || len(f.snapshot(t).Runs) != 1 {
		t.Fatal("revocation or original Run fence lost")
	}
}
