package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestDeliveryContinuationCompletesRetainedSnapshotWithoutEmptyCommit(t *testing.T) {
	ctx := context.Background()
	f := newIntentFixtureWithPolicy(t, true, false, domain.DeliveryOutcomeContractVersion)
	f.r.execute = func(_ context.Context, req agent.Request, event func(agent.Event)) (agent.Result, error) {
		event(agent.Event{Type: "process.started", Data: json.RawMessage(`{"pid":999999}`)})
		if err := os.WriteFile(filepath.Join(req.WorkDir, "test", "greeting.test.mjs"), []byte("// actual retained source change\n"), 0600); err != nil {
			return agent.Result{}, err
		}
		return agent.Result{ExitCode: 0, TreeStopped: true, SessionID: "synthetic-blocked", OutputText: `{"version":1,"status":"blocked","requested_paths":[],"reason":"test dependency not available","summary":"source preserved","delivery_outcome":{"outcome":"blocked","remaining_items":["dependency","tests"],"diagnostic_code":"dependency"}}`}, nil
	}
	f.perform(ctx)
	snap := f.snapshot(t)
	task := snap.Tasks[0]
	if task.DeliveryOutcome == nil || task.DeliveryOutcome.ArtifactState != "accepted" || !task.DeliveryOutcome.Holding {
		t.Fatal("original blocked artifact not retained", task)
	}
	original := f.record.Assignment.Run
	heldHead := task.DeliveryOutcome.Head
	integration := &app.Integrator{Service: f.s, Git: f.r.git}
	input := domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: original.ID, ExpectedHead: heldHead, Reason: "Owner verified original dependency restored"}
	raw, err := integration.ResumeDelivery(ctx, f.owner, "resume-existing", task.ID, input)
	got := decodeIntent[domain.Task](t, raw, err)
	if !got.DeliveryOutcome.ResumeAuthorized {
		t.Fatal("resume not granted", got)
	}
	// Restart Center after durable exact continuation confirmation.
	if err = f.s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f.s = app.New(db, f.s.Dir)
	integration.Service = f.s
	base, err := integration.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	claim := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, FixedHandoffVersion: domain.FixedHandoffVersion, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion, Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Review: true, Cancel: true}}}
	if err = f.s.ReportNodePresence(ctx, f.node, claim); err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, f.node, "continuation-claim", claim, base)
	next := decodeIntent[*domain.Assignment](t, raw, err)
	if next == nil || next.Run.Base != heldHead || next.Run.DeliveryBase != original.Base || next.Run.NodeID != original.NodeID || next.Run.FixedHandoffDigest == "" {
		t.Fatalf("original host/snapshot lost: %+v", next)
	}
	bundle, err := integration.InputBundle(ctx, next.Run)
	if err != nil {
		t.Fatal(err)
	}
	// Restart the Runner with the same durable identity, new exact worktree.
	config := f.r.config
	f.r, err = New(config)
	if err != nil {
		t.Fatal(err)
	}
	f.r.OnEvent = func(Event) {}
	f.r.http.Transport = intentHTTPTransport(t, f, bundle, next.Run.ID)
	f.record = spool{Assignment: *next, Key: "continuation-complete", StartedAt: time.Now(), WorkDir: filepath.Join(f.r.config.DataDir, "runs", "resumed", "workspace")}
	if err = writePrivateJSON(f.r.spoolPath(next.Run.ID), f.record); err != nil {
		t.Fatal(err)
	}
	f.r.execute = func(_ context.Context, req agent.Request, event func(agent.Event)) (agent.Result, error) {
		event(agent.Event{Type: "process.started", Data: json.RawMessage(`{"pid":999999}`)})
		b, err := os.ReadFile(filepath.Join(req.WorkDir, "test", "greeting.test.mjs"))
		if err != nil || !strings.Contains(string(b), "actual retained source change") {
			t.Fatalf("prior snapshot not restored: %q %v", b, err)
		}
		// A previously blocked test-only continuation does not need an empty
		// commit or unrelated source changes. Actual registered checks still run.
		return agent.Result{ExitCode: 0, TreeStopped: true, SessionID: "synthetic-tested", OutputText: `{"version":1,"status":"completed","requested_paths":[],"reason":"","summary":"test dependency restored and relevant checks passed","delivery_outcome":{"outcome":"delivered","remaining_items":[],"diagnostic_code":"none"}}`}, nil
	}
	f.perform(ctx)
	snap = f.snapshot(t)
	task = snap.Tasks[0]
	if f.artifactCalls != 2 || len(snap.Candidates) != 1 || task.DeliveryOutcome == nil || task.DeliveryOutcome.Holding || task.DeliveryOutcome.Outcome != "needs_verification" || task.DeliveryOutcome.Head != heldHead || task.DeliveryOutcome.ArtifactState != "accepted" || task.Repairs != 0 || task.Retries != 0 {
		t.Fatalf("unchanged retained work cannot continue: artifacts=%d task=%+v candidates=%+v", f.artifactCalls, task, snap.Candidates)
	}
	head, err := f.r.git.Head(ctx, f.record.WorkDir)
	if err != nil || head != gitops.OID(heldHead) {
		t.Fatal("an empty commit was fabricated", head, err)
	}
	if snap.Candidates[0].Base != original.Base || snap.Candidates[0].Head != heldHead {
		t.Fatal("candidate dropped cumulative authored diff", snap.Candidates[0])
	}
	for i := 0; i < 2; i++ {
		if err = integration.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	snap = f.snapshot(t)
	if len(snap.Candidates) != 1 || snap.Candidates[0].State != "reviewing" || snap.Tasks[0].DeliveryOutcome.Outcome == "delivered" {
		t.Fatalf("independent validation/review gate bypassed: %+v", snap.Candidates)
	}
}
