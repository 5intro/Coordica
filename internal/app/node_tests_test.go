package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
	"strings"
	"testing"
)

func TestNodeTestsPrivatePermissionsAndEvidence(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	other := nodeConsoleTestActor(t, f, "Same-name fixture")
	assignment := f.claim(t, "claim-node-test")
	if assignment == nil {
		t.Fatal("missing claim")
	}
	d := domain.NodeTestDraft{ID: "example", TaskID: assignment.Task.ID, Name: "Regression", Procedure: "Create authorized test file", ExpectedResult: "Check passes", Enabled: true}
	save := domain.NodeTestSave{Test: d}
	view0, err := f.s.NodeTests(ctx, f.node, f.node.NodeID)
	if err != nil || !view0.Permission.Enabled || view0.Permission.Version != 0 {
		t.Fatalf("missing default access %+v %v", view0, err)
	}
	raw, err := f.s.SaveNodeTest(ctx, f.node, "save", save)
	v := decodeTest[domain.NodeTest](t, raw, err)
	if v.NodeID != f.node.NodeID || v.Evidence != nil || v.Version != 1 {
		t.Fatalf("bad definition %+v", v)
	}
	otherView, err := f.s.NodeTests(ctx, other, other.NodeID)
	if err != nil || len(otherView.Tests) != 0 || len(otherView.Checks) != 0 || !otherView.Permission.Enabled || otherView.Permission.Version != 0 {
		t.Fatal(otherView, err)
	}
	_, err = f.s.NodeTests(ctx, other, f.node.NodeID)
	assertNodeConsoleError(t, err, "forbidden")
	_, err = f.s.SaveNodeTest(ctx, other, "steal", save)
	assertNodeConsoleError(t, err, "forbidden")
	save.ExpectedVersion = 1
	save.Test.RunID = assignment.Run.ID
	save.Test.CheckName = "unit"
	save.Test.DeliveryID = "delivery_fixture"
	_, err = f.s.SaveNodeTest(ctx, f.node, "running", save)
	assertNodeConsoleError(t, err, "forbidden")
	// Persist the same authenticated fixed receipt shape used by node delivery,
	// in a synthetic fixture. No provider or user project is invoked.
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		r := assignment.Run
		r.Quiescent = true
		r.FinishedAt = &f.now
		r.State = "succeeded"
		r.Head = strings.Repeat("a", 40)
		if err := tx.Put("run", r.ID, r); err != nil {
			return err
		}
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		g := nodedelivery.Grant{ProjectID: p.ID, DeliveryID: "delivery_fixture", TaskID: r.TaskID, NodeID: r.NodeID, RunID: r.ID, Spec: domain.PullRequestSpec{Head: r.Head}, Checks: []domain.Check{{Name: "unit"}}}
		rec := nodedelivery.Receipt{Grant: g, Stage: "branch_pending", Evidence: &nodedelivery.Evidence{Quiescent: true, Head: r.Head, SelfReview: "reviewed", Checks: []domain.CheckResult{{Name: "unit", Passed: true, ExitCode: 0}}}}
		return tx.Put("node_delivery", r.TaskID, nodeDeliveryBinding{Grant: g, LastReceipt: &rec})
	}); err != nil {
		t.Fatal(err)
	}
	before := f.snapshot(t).Project.TestPolicyVersion
	raw, err = f.s.SaveNodeTest(ctx, f.node, "link", save)
	v = decodeTest[domain.NodeTest](t, raw, err)
	if v.Evidence == nil || v.Evidence.State != "passed" || v.Evidence.Source != "node_delivery" {
		t.Fatalf("missing receipt %+v", v)
	}
	view, err := f.s.NodeTests(ctx, f.node, f.node.NodeID)
	if err != nil || len(view.Checks) != 1 || view.Checks[0].DeliveryID != "delivery_fixture" || len(view.Executions) != 0 {
		t.Fatalf("bad listing %+v %v", view, err)
	}
	history, historyErr := f.s.NodeTestExecutions(ctx, f.node, "")
	if historyErr != nil || len(history.Executions) != 1 || history.Executions[0].NodeID != f.node.NodeID || history.Executions[0].Result != "passed" {
		t.Fatal(history, historyErr)
	}
	foreignHistory, foreignHistoryErr := f.s.NodeTestExecutions(ctx, other, "")
	if foreignHistoryErr != nil || len(foreignHistory.Executions) != 0 {
		t.Fatal(foreignHistory, foreignHistoryErr)
	}
	foreign, foreignErr := f.s.NodeTests(ctx, other, other.NodeID)
	if foreignErr != nil || len(foreign.Executions) != 0 {
		t.Fatal("foreign execution leak", foreign, foreignErr)
	}
	save.ExpectedVersion = 2
	save.Test.Procedure = "Different test"
	_, err = f.s.SaveNodeTest(ctx, f.node, "changed", save)
	assertNodeConsoleError(t, err, "invalid_input")
	if f.snapshot(t).Project.TestPolicyVersion != before {
		t.Fatal("private catalog changed project policy")
	}
	raw, err = f.s.SetNodeTestPermission(ctx, f.owner, "disable", f.node.NodeID, domain.NodeTestPermissionSave{ExpectedVersion: 0, Enabled: false})
	_ = decodeTest[domain.NodeTestPermission](t, raw, err)
	_, err = f.s.SaveNodeTest(ctx, f.node, "save", domain.NodeTestSave{PermissionVersion: 0, Test: d})
	assertNodeConsoleError(t, err, "forbidden")
	view, err = f.s.NodeTests(ctx, f.node, f.node.NodeID)
	if err != nil || view.Permission.Enabled || view.Permission.Version != 1 || len(view.Tests) != 0 || len(view.Checks) != 0 || len(view.Executions) != 0 {
		t.Fatalf("disabled view leaked %+v %v", view, err)
	}
	history, historyErr = f.s.NodeTestExecutions(ctx, f.node, "")
	if historyErr != nil || history.Permission.Enabled || len(history.Executions) != 0 || history.NextCursor != "" {
		t.Fatal(history, historyErr)
	}
	ownerView, err := f.s.NodeTests(ctx, f.owner, f.node.NodeID)
	if err != nil || len(ownerView.Tests) != 1 {
		t.Fatalf("owner cannot inspect %+v %v", ownerView, err)
	}
	// Owner re-enabling must require the new permission version; stale replay
	// of a prior default-enabled grant is not accepted.
	raw, err = f.s.SetNodeTestPermission(ctx, f.owner, "reenable", f.node.NodeID, domain.NodeTestPermissionSave{ExpectedVersion: 1, Enabled: true})
	_ = decodeTest[domain.NodeTestPermission](t, raw, err)
	_, err = f.s.SaveNodeTest(ctx, f.node, "save", domain.NodeTestSave{PermissionVersion: 0, Test: d})
	assertNodeConsoleError(t, err, "version_conflict")
	if _, err = f.s.RevokeNode(ctx, f.owner, "revoke", f.node.NodeID); err != nil {
		t.Fatal(err)
	}
	_, err = f.s.NodeTests(ctx, f.node, f.node.NodeID)
	assertNodeConsoleError(t, err, "forbidden")
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		read, manage, err := nodeOwnTestCapabilities(tx, f.node.NodeID)
		if read || manage {
			t.Fatal("revoked node retained capability")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete("project", "project") }); err != nil {
		t.Fatal(err)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		read, manage, err := nodeOwnTestCapabilities(tx, other.NodeID)
		if read || manage {
			t.Fatal("node without project retained capability")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNodeOwnTestLinksAcceptedAutonomousDeliveryReceipt(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixture(t)
	local, g := localDelivery(t, f, h)
	r, err := local.Advance(ctx, *g)
	if err != nil || r.Stage != "branch_pending" {
		t.Fatalf("local receipt %s: %v", r.Stage, err)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
		t.Fatal(err)
	}
	raw, err := f.s.SetNodeTestPermission(ctx, f.owner, "own-test-permission", f.node.NodeID, domain.NodeTestPermissionSave{Enabled: true})
	perm := decodeTest[domain.NodeTestPermission](t, raw, err)
	view, err := f.s.NodeTests(ctx, f.node, f.node.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	var link domain.NodeTestCheckRef
	for _, ref := range view.Checks {
		if ref.DeliveryID == g.DeliveryID {
			link = ref
			break
		}
	}
	if link.RunID != g.RunID || link.Commit != g.Spec.Head || link.State != "passed" {
		t.Fatalf("actual receipt not available %+v", view.Checks)
	}
	in := domain.NodeTestSave{PermissionVersion: perm.Version, Test: domain.NodeTestDraft{ID: "local-regression", TaskID: g.TaskID, Name: "Local check", Procedure: "Run approved check", ExpectedResult: "Pass", Enabled: true, RunID: link.RunID, CheckName: link.CheckName, DeliveryID: link.DeliveryID}}
	raw, err = f.s.SaveNodeTest(ctx, f.node, "own-test-link", in)
	saved := decodeTest[domain.NodeTest](t, raw, err)
	if saved.Evidence == nil || saved.Evidence.Commit != g.Spec.Head || saved.Evidence.State != "passed" {
		t.Fatalf("wrong evidence %+v", saved)
	}
}
