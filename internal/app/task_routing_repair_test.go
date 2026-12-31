package app

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
)

func TestTaskRoutingAndShareHandoffCannotLoseQueuedFixedRepair(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	other := sf.recoveryNode(t, "Local runner", 2)
	start := f.snapshot(t).Tasks[0]
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "repair-share", domain.WorkShareCreateRequest{Title: "Original work", NodeID: f.node.NodeID})
	share := itDecode[domain.WorkShare](t, raw, err)
	raw, err = f.s.BindTaskWorkShare(ctx, f.owner, "task-share", start.ID, domain.TaskWorkShareRequest{ExpectedVersion: start.Version, WorkShareID: share.ID, Reason: "Owner assigns original node"})
	start = itDecode[domain.Task](t, raw, err)
	raw, err = f.s.CreateWorkShare(ctx, f.owner, "other-share", domain.WorkShareCreateRequest{Title: "Another work share", NodeID: other.NodeID})
	otherShare := itDecode[domain.WorkShare](t, raw, err)
	raw, err = f.s.BindTaskRouting(ctx, f.owner, "initial-route", start.ID, domain.TaskRoutingRequest{ExpectedVersion: start.Version, DevelopmentNodeID: f.node.NodeID, MergeNodeID: "center", Reason: "Owner confirms initial role"})
	_ = itDecode[domain.Task](t, raw, err)
	f.implement(t, "src/feature.txt")
	candidate := f.candidate(t)
	review := f.claim(t, "review")
	if _, err = f.s.Complete(ctx, f.node, "request-repair", review.Run.ID, domain.CompleteRequest{
		Generation: review.Run.Generation, Status: "succeeded", Quiescent: true,
		Review: testReview(review, domain.Review{Candidate: candidate.Commit, Verdict: "changes_requested", Summary: "Fix material", Findings: []string{"Fix issue"}}),
	}); err != nil {
		t.Fatal(err)
	}
	before := f.snapshot(t)
	task := before.Tasks[0]
	candidate = before.Candidates[0]
	if task.State != "ready" || task.Repairs != 1 || task.CurrentCandidateID != "" || task.CurrentRunID != "" || candidate.State != "rejected" {
		t.Fatal("fixture lacks queued repair with cleared candidate pointer", task, candidate)
	}
	_, err = f.s.BindTaskRouting(ctx, f.owner, "would-lose-fixed-material", task.ID, domain.TaskRoutingRequest{ExpectedVersion: task.Version, DevelopmentNodeID: other.NodeID, MergeNodeID: "center", Reason: "Original node reassignment"})
	assertFixedRepairConflict(t, err)
	_, err = f.s.BindTaskRouting(ctx, f.owner, "would-lose-repair-on-role-change", task.ID, domain.TaskRoutingRequest{ExpectedVersion: task.Version, DevelopmentNodeID: f.node.NodeID, ReviewNodeID: other.NodeID, MergeNodeID: "center", Reason: "Change reviewer only"})
	assertFixedRepairConflict(t, err)
	_, err = f.s.BindTaskWorkShare(ctx, f.owner, "would-lose-share-material", task.ID, domain.TaskWorkShareRequest{ExpectedVersion: task.Version, WorkShareID: otherShare.ID, Reason: "Other work share"})
	assertFixedRepairConflict(t, err)
	_, err = f.s.BindWorkShare(ctx, f.owner, "would-lose-share-binding", share.ID, domain.WorkShareBindRequest{ExpectedVersion: share.Version, NodeID: other.NodeID, Reason: "Other responsible node"})
	assertFixedRepairConflict(t, err)
	after := f.snapshot(t)
	if !reflect.DeepEqual(before.Tasks, after.Tasks) || !reflect.DeepEqual(before.Candidates, after.Candidates) ||
		!reflect.DeepEqual(before.Runs, after.Runs) || !reflect.DeepEqual(before.WorkShares, after.WorkShares) {
		t.Fatal("rejected routing changed task, candidate, runs or work shares")
	}
	if got := sf.recoveryClaim(t, other, "wrong-node-repair", recoveryCapabilities("codex")); got != nil {
		t.Fatal("other Runner claimed original repair", got)
	}
	repair := f.claim(t, "implement")
	if repair.Run.Base != candidate.Commit || repair.Run.CandidateID != candidate.ID ||
		repair.Run.NodeID != f.node.NodeID || repair.Run.AuthorizationVersion != task.AuthorizationVersion ||
		repair.Run.Generation != task.Generation+1 || repair.Task.Repairs != task.Repairs {
		t.Fatal("recovery lost fixed candidate, original node or consumed repair allowance", repair)
	}
}

func assertFixedRepairConflict(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "固定修复候选") {
		t.Fatalf("unsafe routing was not explicitly rejected: %v", err)
	}
}
