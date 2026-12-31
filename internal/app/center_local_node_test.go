package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/domain"
)

func TestCenterLocalNodeProvisionStableAndDisabled(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	a, err := f.s.EnsureCenterLocalNode(ctx, "Center 本机", "test")
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.s.EnsureCenterLocalNode(ctx, "different host title", "test")
	if err != nil || a != b {
		t.Fatalf("local identity changed: %v", err)
	}
	actor, err := f.s.Authenticate(ctx, a.Token)
	if err != nil || actor.Role != "node" || actor.NodeID != a.NodeID {
		t.Fatal("not a scoped node", err)
	}
	if f.s.CenterLocalAdmission(ctx, a.NodeID) {
		t.Fatal("provisioning admitted development automatically")
	}
	var n domain.Node
	for _, node := range f.snapshot(t).Nodes {
		if node.ID == a.NodeID {
			n = node
		}
	}
	if !n.LocalCenter || !n.DisabledNewWork || !n.SchedulingConfigured || n.Name != "Center 本机" {
		t.Fatal("wrong initial node state")
	}
	caps := []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true, Review: true}}
	if err = f.s.ReportNodePresence(ctx, actor, domain.ClaimRequest{Capabilities: caps}); err != nil {
		t.Fatal(err)
	}
	raw, err := f.s.ConfigureNode(ctx, f.owner, "local-enable", n.ID, domain.NodeConfigureRequest{ExpectedVersion: n.Version, Name: n.Name, Capacity: 1, Tools: []domain.ToolScheduling{{Tool: "codex", Enabled: true, Implement: true, Review: true}}})
	configured := decodeTest[domain.Node](t, raw, err)
	if configured.DisabledNewWork || !configured.LocalCenter {
		t.Fatal("Owner configuration lost the local identity")
	}
	// Preserve existing project pause/approval gates. Enabling the local
	// node never changes project state.
	project, err := f.s.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f.s.CenterLocalAdmission(ctx, n.ID) == project.Paused {
		t.Fatal("incorrect local preflight gate")
	}
	if _, err = f.s.RevokeNode(ctx, f.owner, "local-revoke", n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Authenticate(ctx, a.Token); err == nil {
		t.Fatal("revoked identity authenticated")
	}
	if f.s.CenterLocalAdmission(ctx, a.NodeID) {
		t.Fatal("revoked node admitted")
	}
	c, err := f.s.EnsureCenterLocalNode(ctx, "again", "test")
	if err != nil || c != a {
		t.Fatal("revoked identity replaced", err)
	}
	if err = os.Remove(filepath.Join(f.s.Dir, "center-local-node.token")); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.EnsureCenterLocalNode(ctx, "again", "test"); err == nil {
		t.Fatal("lost identity silently reprovisioned")
	}
}
