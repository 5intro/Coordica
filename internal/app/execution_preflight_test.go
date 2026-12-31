package app

import (
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestWindowsDeniedReviewRequiresNewReadOnlyProof(t *testing.T) {
	ctx := t.Context()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var node domain.Node
		if err := tx.Get("node", f.node.NodeID, &node); err != nil {
			return err
		}
		node.Platform = "windows/amd64"
		return tx.Put("node", node.ID, node)
	}); err != nil {
		t.Fatal(err)
	}
	ready := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), ReviewContractVersion: domain.ReviewContractVersion,
		AssignmentContextVersion: domain.AssignmentContextVersion, ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{
			{Tool: "codex", Role: "implement", Ready: true, Code: "ready"}, {Tool: "codex", Role: "review", Ready: true, Code: "ready"},
		}}
	if err := f.s.ReportNodePresence(ctx, f.node, ready); err != nil {
		t.Fatal(err)
	}
	raw, err := f.w.Claim(ctx, f.node, "review", ready)
	a := itDecode[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Kind != "review" {
		t.Fatal("no review")
	}
	denial := domain.CompleteRequest{Generation: a.Run.Generation, Status: domain.CompletionTerminalFailure,
		Quiescent: true, ExecutionFailureCode: "command_denied"}
	if _, err = f.s.Complete(ctx, f.node, "denied", a.Run.ID, denial); err != nil {
		t.Fatal(err)
	}
	task := f.snapshot(t).Tasks[0]
	resume := func(key string) error {
		_, err := f.s.TaskAction(ctx, f.owner, key, task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version})
		return err
	}
	implementationOnly := ready
	implementationOnly.ExecutionPreflights = ready.ExecutionPreflights[:1]
	if err = f.s.ReportNodePresence(ctx, f.node, implementationOnly); err != nil {
		t.Fatal(err)
	}
	if resume("wrong role") == nil {
		t.Fatal("development proof resumed a denied read-only review")
	}
	if err = f.s.ReportNodePresence(ctx, f.node, ready); err != nil {
		t.Fatal(err)
	}
	if err = resume("fresh role"); err != nil {
		t.Fatal(err)
	}
}
