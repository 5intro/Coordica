package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPendingClaimCannotOverrideFreshMissingPreflight(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	owner := f.recoveryNode(t, "Reviewer", 2)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if err := tx.Get("node", f.node.NodeID, &n); err != nil {
			return err
		}
		n.Platform = "windows/amd64"
		return tx.Put("node", n.ID, n)
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := f.s.BindTaskRouting(ctx, f.owner, "assigned-for-fixture", f.task.ID, domain.TaskRoutingRequest{ExpectedVersion: f.task.Version, DevelopmentNodeID: f.node.NodeID, ReviewNodeID: owner.NodeID, Reason: "fixture"})
	_ = decodeTest[domain.Task](t, raw, err)
	caps := recoveryCapabilities("codex")
	old := domain.ClaimRequest{Capabilities: caps, ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Code: "ready", Ready: true}}}
	claim := func(key string, req domain.ClaimRequest) *domain.Assignment {
		t.Helper()
		response, err := f.s.Claim(ctx, f.node, key, req, strings.Repeat("a", 40))
		return decodeTest[*domain.Assignment](t, response, err)
	}
	readNode := func() domain.Node {
		t.Helper()
		var node domain.Node
		if err := f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("node", f.node.NodeID, &node) }); err != nil {
			t.Fatal(err)
		}
		return node
	}
	if got := claim("without-independent-presence", old); got != nil {
		t.Fatal("claim-only ready evidence created a Run")
	}
	if err = f.s.ReportNodePresence(ctx, f.node, old); err != nil {
		t.Fatal(err)
	}
	// Original Runner pending claim was persisted before a transport failure;
	// it never reached Center. On restart/config change, current cache is absent
	// and Runner reports fresh telemetry without ready evidence.
	missing := domain.ClaimRequest{Capabilities: caps, ExecutionPreflightVersion: 1}
	if err = f.s.ReportNodePresence(ctx, f.node, missing); err != nil {
		t.Fatal(err)
	}
	before := readNode()
	got := claim("original-transport-failed-claim", old)
	if got != nil {
		t.Fatalf("stale persisted positive receipt created Run %s before fresh role preflight", got.Run.ID)
	}
	if !reflect.DeepEqual(before, readNode()) {
		t.Fatal("stale claim changed the latest independent node telemetry")
	}
	if err = f.s.ReportNodePresence(ctx, f.node, old); err != nil {
		t.Fatal(err)
	}
	if got = claim("original-transport-failed-claim", old); got != nil {
		t.Fatal("sealed null claim later created a Run")
	}
	var problem *domain.Error
	if _, err := f.s.Claim(ctx, f.node, "original-transport-failed-claim", missing, strings.Repeat("a", 40)); !errors.As(err, &problem) || problem.Code != "idempotency_conflict" {
		t.Fatal("same key with changed payload did not conflict", err)
	}
	bad := old
	bad.ExecutionPreflights = []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Code: "windows_command_denied"}}
	before = readNode()
	if got = claim("obsolete-negative", bad); got != nil {
		t.Fatal("obsolete negative unexpectedly claimed")
	}
	if !reflect.DeepEqual(before, readNode()) || f.snapshot(t).Tasks[0].HoldReason != "" {
		t.Fatal("obsolete negative changed telemetry or blocked a task")
	}
	f.now = f.now.Add(31 * time.Second)
	if got = claim("expires-before-arrival", old); got != nil {
		t.Fatal("expired independent presence created a Run")
	}
	if err = f.s.ReportNodePresence(ctx, f.node, old); err != nil {
		t.Fatal(err)
	}
	got = claim("fresh-committed", old)
	if got == nil {
		t.Fatal("fresh proof did not create implementation")
	}
	if err = f.s.ReportNodePresence(ctx, f.node, missing); err != nil {
		t.Fatal(err)
	}
	before = readNode()
	replay := claim("fresh-committed", old)
	if replay == nil || !reflect.DeepEqual(got, replay) {
		t.Fatal("original committed claim did not replay unchanged")
	}
	if !reflect.DeepEqual(before, readNode()) || len(f.snapshot(t).Runs) != 1 {
		t.Fatal("committed replay changed telemetry or created a duplicate execution")
	}
}
