package app

import (
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestTaskLifecycleChildWithParentShareHonorsDevelopmentOverride(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	other := f.recoveryNode(t, "Node", 2)
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "share", domain.WorkShareCreateRequest{Title: "shared", NodeID: f.node.NodeID})
	sh := decodeTest[domain.WorkShare](t, raw, err)
	raw, err = f.s.CreateTask(ctx, f.owner, "parent", domain.Task{
		Title: "Parent", Description: "Explicit host", Acceptance: "Test", AllowedPaths: []string{"src/a"}, Tool: "codex",
		MaxRunSeconds: 60, WorkShareID: sh.ID, DevelopmentNodeID: other.NodeID,
	})
	parent := decodeTest[domain.Task](t, raw, err)
	// The new task form posts both the selected parent and its share ID.
	raw, err = f.s.CreateTask(ctx, f.owner, "child", domain.Task{
		Title: "Child", Description: "Inherited host", Acceptance: "Test", AllowedPaths: []string{"src/b"}, Tool: "codex",
		MaxRunSeconds: 60, ParentTaskID: parent.ID, WorkShareID: parent.WorkShareID,
	})
	child := decodeTest[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "approve child", child.ID, "approve", domain.VersionRequest{ExpectedVersion: child.Version}); err != nil {
		t.Fatal(err)
	}
	if a := f.claim(t, "share claim"); a != nil {
		t.Fatalf("share owner took child assigned to parent override: child=%v, wrong node=%v", a.Task.ID == child.ID, a.Run.NodeID == f.node.NodeID)
	}
	a := f.recoveryClaim(t, other, "inherited", recoveryCapabilities("codex"))
	if a == nil || a.Task.ID != child.ID || a.Run.NodeID != parent.DevelopmentNodeID {
		t.Fatal("child lost parent development node")
	}
}

func TestTaskLifecycleShareHandoffBeforeFirstClaimKeepsMergeBound(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	other := f.recoveryNode(t, "Node", 2)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		p.RepositoryURL = "https://github.com/owner/repo"
		p.Publication = &domain.PublicationPolicy{Mode: "github", DeliveryMode: "node", RequiredChecks: []string{"ci"}}
		return tx.Put("project", p.ID, p)
	}); err != nil {
		t.Fatal(err)
	}
	seedCurrentPolicyBaseline(t, f.s)
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "share", domain.WorkShareCreateRequest{Title: "shared", NodeID: f.node.NodeID})
	sh := decodeTest[domain.WorkShare](t, raw, err)
	raw, err = f.s.CreateTask(ctx, f.owner, "delivery draft", domain.Task{
		Title: "Delivery", Description: "Develop on share", Acceptance: "Test", AllowedPaths: []string{"src/b"}, Tool: "codex",
		MaxRunSeconds: 60, WorkShareID: sh.ID, ReviewNodeID: f.node.NodeID, MergeNodeID: f.node.NodeID,
	})
	task := decodeTest[domain.Task](t, raw, err)
	if _, err = f.s.TaskAction(ctx, f.owner, "approve delivery", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.BindWorkShare(ctx, f.owner, "handoff", sh.ID, domain.WorkShareBindRequest{
		ExpectedVersion: sh.Version, NodeID: other.NodeID, Reason: "before claim",
	}); err != nil {
		t.Fatal(err)
	}
	claim := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), NodeDeliveryRepository: "owner/repo"}
	raw, err = f.s.Claim(ctx, other, "claim", claim, strings.Repeat("a", 40))
	a := decodeTest[*domain.Assignment](t, raw, err)
	if a == nil || a.Task.ID != task.ID || a.Run.NodeID != other.NodeID {
		t.Fatal("missing development assignment")
	}
	if a.Task.MergeNodeID != a.Run.NodeID || a.Task.ReviewNodeID != task.ReviewNodeID {
		t.Fatal("accepted an implementation whose merge is bound to another node")
	}
}
