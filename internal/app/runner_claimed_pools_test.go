package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestRunnerClaimedRequirementUsesOnlyFixedAuthorizedRevision(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	other := nodeConsoleTestActor(t, f, "Node")
	raw, err := f.s.CreateRequirement(ctx, f.owner, "owner-fixed", domain.Requirement{Title: "Authorized version", Body: "fixed authorized requirement body"})
	requirement := decodeTest[domain.Requirement](t, raw, err)
	raw, err = f.s.SubmitRequirement(ctx, other, "private-other", domain.RequirementProposal{Title: "PRIVATE_OTHER_TITLE", Body: "PRIVATE_OTHER_BODY"})
	unrelated := decodeTest[domain.Requirement](t, raw, err)
	raw, err = f.s.SubmitRequirement(ctx, f.node, "own-unlinked-proposal", domain.RequirementProposal{Title: "Own unlinked proposal", Body: "for Leader only"})
	own := decodeTest[domain.Requirement](t, raw, err)
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if err := tx.Get("task", f.task.ID, &task); err != nil {
			return err
		}
		task.DevelopmentNodeID = f.node.NodeID
		task.RequirementIDs = []string{requirement.ID}
		task.RequirementRevisions = map[string]int64{requirement.ID: 1}
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	before, err := f.s.NodeSnapshot(ctx, f.node)
	if err != nil || len(before.Tasks) != 0 || len(before.Workbench.ClaimedRequirements) != 0 || len(before.Requirements) != 1 || before.Requirements[0].ID != own.ID {
		t.Fatal("before claim scope", err, before)
	}
	claim := f.claim(t, "actual-claim")
	if claim == nil || claim.Run.RequirementRevisions[requirement.ID] != 1 {
		t.Fatal("fixed Run not granted")
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		current := requirement
		current.ContentRevision = 2
		current.Version++
		current.Title = "PRIVATE_NEW_TITLE"
		current.Body = "PRIVATE_NEW_BODY"
		current.RelatedIDs = []string{unrelated.ID}
		if err := tx.Put("requirement", current.ID, current); err != nil {
			return err
		}
		return f.s.saveRequirementRevision(tx, f.owner, current, "synthetic later revision")
	}); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.NodeSnapshot(ctx, f.node)
	if err != nil || len(got.Tasks) != 1 || len(got.Runs) != 1 || len(got.Workbench.ClaimedRequirements) != 1 {
		t.Fatal("actual own claimed requirement absent", err, got)
	}
	receipt := got.Workbench.ClaimedRequirements[0]
	if receipt.RunID != claim.Run.ID || receipt.TaskID != claim.Task.ID || receipt.RequirementID != requirement.ID || receipt.ContentRevision != 1 || receipt.Body != requirement.Body {
		t.Fatal("pinned receipt changed", receipt)
	}
	encoded, _ := json.Marshal(got)
	for _, private := range []string{"PRIVATE_NEW", "PRIVATE_OTHER", unrelated.ID, other.NodeID} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("foreign/current version leaked", private)
		}
	}
	if len(got.Requirements) != 1 || got.Requirements[0].ID != own.ID {
		t.Fatal("own proposal history mixed with claimed requirements")
	}
}

func TestRunnerReviewPoolIncludesActualReviewerRunNotOtherNodes(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	impl := f.implement(t, "src/feature.txt")
	raw, err := f.s.CreatePairing(ctx, f.owner, "review-pair", "Node")
	pair := itDecode[map[string]string](t, raw, err)
	registration, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "Node", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	reviewer, err := f.s.Authenticate(ctx, registration.Token)
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.s.NodeSnapshot(ctx, reviewer)
	if err != nil || len(before.Tasks) != 0 || len(before.Workbench.Reviews) != 0 {
		t.Fatal("unclaimed review leaked", err, before)
	}
	base, err := f.w.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, reviewer, "actual-review", domain.ClaimRequest{ReviewContractVersion: domain.ReviewContractVersion, AssignmentContextVersion: domain.AssignmentContextVersion, Capabilities: []domain.Capability{{Tool: "claude", Available: true, Structured: true, Cancel: true, Review: true}}}, base)
	assignment := itDecode[*domain.Assignment](t, raw, err)
	if assignment == nil || assignment.Run.Kind != "review" || assignment.Run.NodeID != reviewer.NodeID {
		t.Fatal("review not granted", assignment)
	}
	got, err := f.s.NodeSnapshot(ctx, reviewer)
	if err != nil || len(got.Workbench.Reviews) != 1 || len(got.Runs) != 1 || len(got.Tasks) != 1 {
		t.Fatal("review pool missing own actual assignment", err, got)
	}
	r := got.Workbench.Reviews[0]
	if r.ID != assignment.Run.ID || r.RunID != assignment.Run.ID || r.CandidateID != assignment.Run.CandidateID || r.Commit != assignment.Run.Base {
		t.Fatal("wrong fixed review identity", r)
	}
	if _, err = f.s.Complete(ctx, reviewer, "review-receipt", assignment.Run.ID, domain.CompleteRequest{Generation: assignment.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(*assignment, domain.Review{Candidate: assignment.Run.Base, Verdict: "changes_requested", Summary: "PRIVATE_REVIEW_RAW", Findings: []string{"PRIVATE_REVIEW_RAW"}})}); err != nil {
		t.Fatal(err)
	}
	after, err := f.s.NodeSnapshot(ctx, reviewer)
	if err != nil || len(after.Workbench.Reviews) != 1 || after.Workbench.Reviews[0].Verdict != "changes_requested" {
		t.Fatal("immutable review result missing", err, after.Workbench)
	}
	data, _ := json.Marshal(after)
	if strings.Contains(string(data), "PRIVATE_REVIEW_RAW") || strings.Contains(string(data), impl.Run.ID) || strings.Contains(string(data), impl.Run.NodeID) {
		t.Fatal("reviewer accessed another node's raw facts")
	}
}
