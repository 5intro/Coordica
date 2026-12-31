package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestWorkspaceAccessIsAuthenticatedAndProjectScoped(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	other := nodeConsoleTestActor(t, f, "Node")
	assignment := f.claim(t, "historical")
	if assignment == nil {
		t.Fatal("missing original historical run")
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		// An old run remains owned by the first node, while the current Task
		// belongs to another node. Simulate the already reconciled transfer.
		run := assignment.Run
		run.State = "failed"
		run.Quiescent = true
		if err := tx.Put("run", run.ID, run); err != nil {
			return err
		}
		task := assignment.Task
		task.DevelopmentNodeID = other.NodeID
		task.Title = "PRIVATE_NEW_TITLE"
		task.Description = "PRIVATE_NEW_DESCRIPTION"
		task.Acceptance = "PRIVATE_NEW_ACCEPTANCE"
		task.CurrentRunID = "private-other-run"
		task.CurrentCandidateID = "private-other-candidate"
		task.Generation++
		return tx.Put("task", task.ID, task)
	}); err != nil {
		t.Fatal(err)
	}
	owner := f.snapshot(t)
	if owner.WorkspaceAccess == nil || owner.WorkspaceAccess.Role != "owner" || owner.WorkspaceAccess.NodeID != "" ||
		owner.WorkspaceAccess.ProjectID != owner.Project.ID || !slices.Contains(owner.WorkspaceAccess.Capabilities, "manage_nodes") {
		t.Fatal("missing authenticated Owner authority descriptor", owner.WorkspaceAccess)
	}
	node, err := f.s.NodeSnapshot(ctx, f.node)
	if err != nil || node.WorkspaceAccess == nil || node.WorkspaceAccess.Role != "node" || node.WorkspaceAccess.NodeID != f.node.NodeID ||
		node.WorkspaceAccess.ProjectID != owner.Project.ID || !slices.Contains(node.WorkspaceAccess.Capabilities, domain.WorkspaceSubmitRequirement) ||
		!domain.ValidNodeWorkspaceAccess(node.WorkspaceAccess, node.Node.ID) {
		t.Fatal("missing scoped node descriptor", err, node.WorkspaceAccess)
	}
	if len(node.HistoricalTaskIDs) != 1 || node.HistoricalTaskIDs[0] != assignment.Task.ID || len(node.Tasks) != 1 || node.Tasks[0].CurrentRunID != assignment.Run.ID ||
		len(node.Runs) != 1 || node.Runs[0].ID != assignment.Run.ID || len(node.AssignedTaskIDs) != 0 {
		t.Fatal("historical task lost or became current", node)
	}
	encoded, _ := json.Marshal(node)
	for _, forbidden := range []string{"PRIVATE_NEW", "private-other-run", "private-other-candidate", other.NodeID, "manage_nodes", "manage_leader", "repository_url"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatal("historical view leaked new scope", forbidden)
		}
	}
	successor, err := f.s.NodeSnapshot(ctx, other)
	if err != nil || len(successor.AssignedTaskIDs) != 0 || len(successor.Tasks) != 0 || len(successor.Runs) != 0 {
		t.Fatal("new assignee saw task before claim", err, successor)
	}
	if _, err = f.s.Snapshot(ctx, f.node); err == nil {
		t.Fatal("node received Owner snapshot")
	}
	if _, err = f.s.NodeSnapshot(ctx, f.owner); err == nil {
		t.Fatal("Owner impersonated node")
	}
	if _, err = f.s.RevokeNode(ctx, f.owner, "revoke-role", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	if denied, err := f.s.NodeSnapshot(ctx, f.node); err == nil || denied.WorkspaceAccess != nil {
		t.Fatal("revoked actor retained role metadata")
	}
}

func TestPairedNodeWithoutProjectCannotAdvertiseSubmissionAuthority(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, dir)
	owner := Actor{ID: "owner", Role: "owner"}
	raw, err := s.CreatePairing(ctx, owner, "invite", "Node")
	invitation := decodeTest[map[string]string](t, raw, err)
	registered, err := s.Register(ctx, domain.RegisterRequest{Code: invitation["code"], Name: "Node", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := s.Authenticate(ctx, registered.Token)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.NodeSnapshot(ctx, actor)
	if err != nil || snap.WorkspaceAccess == nil || snap.WorkspaceAccess.ProjectID != "" || snap.WorkspaceAccess.NodeID != actor.NodeID ||
		slices.Contains(snap.WorkspaceAccess.Capabilities, domain.WorkspaceSubmitRequirement) ||
		slices.Contains(snap.WorkspaceAccess.Capabilities, domain.WorkspaceReadOwnTests) ||
		slices.Contains(snap.WorkspaceAccess.Capabilities, domain.WorkspaceManageOwnTests) {
		t.Fatal("unregistered project exposed submissions", snap.WorkspaceAccess, err)
	}
	if _, err = s.SubmitRequirement(ctx, actor, "no-project", domain.RequirementProposal{Title: "Fixture", Body: "No project"}); err == nil {
		t.Fatal("submission unexpectedly succeeded")
	}
}

func TestNodeTestCapabilitiesDefaultOnAndExplicitOwnerDisable(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	other := nodeConsoleTestActor(t, f, "Node")
	check := func(actor Actor, want bool) {
		t.Helper()
		snap, err := f.s.NodeSnapshot(ctx, actor)
		if err != nil || !snap.NodeTestsSupported || snap.WorkspaceAccess == nil {
			t.Fatal(err, snap)
		}
		for _, cap := range []string{domain.WorkspaceReadOwnTests, domain.WorkspaceManageOwnTests} {
			if slices.Contains(snap.WorkspaceAccess.Capabilities, cap) != want {
				t.Fatal("incorrect own test permission", cap, snap.WorkspaceAccess)
			}
		}
	}
	check(f.node, true)
	check(other, true)
	raw, err := f.s.SetNodeTestPermission(ctx, f.owner, "disable-tests", f.node.NodeID, domain.NodeTestPermissionSave{ExpectedVersion: 0, Enabled: false})
	denied := decodeTest[domain.NodeTestPermission](t, raw, err)
	check(f.node, false)
	check(other, true)
	if _, err = f.s.SetNodeTestPermission(ctx, f.owner, "enable-tests", f.node.NodeID, domain.NodeTestPermissionSave{ExpectedVersion: denied.Version, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	check(f.node, true)
	check(other, true)
	if _, err = f.s.RevokeNode(ctx, f.owner, "revoke-test-cap", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	if got, err := f.s.NodeSnapshot(ctx, f.node); err == nil || got.WorkspaceAccess != nil {
		t.Fatal("revoked node retained test capability")
	}
}
