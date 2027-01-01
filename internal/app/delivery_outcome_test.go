package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func deliveryFixtureClaim(t *testing.T, f *itFixture, key string) domain.Assignment {
	t.Helper()
	ctx := context.Background()
	req := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, FixedHandoffVersion: domain.FixedHandoffVersion, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion, Capabilities: recoveryCapabilities("codex")}
	if err := f.s.ReportNodePresence(ctx, f.node, req); err != nil {
		t.Fatal(err)
	}
	base, err := f.w.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := f.s.Claim(ctx, f.node, key, req, base)
	run := itDecode[*domain.Assignment](t, raw, err)
	if run == nil || run.Run.Kind != "implement" || run.Run.DeliveryOutcomeVersion != domain.DeliveryOutcomeContractVersion {
		t.Fatal(run)
	}
	return *run
}

func deliveryFixtureArtifact(t *testing.T, f *itFixture, source domain.Assignment, filename string) (gitops.OID, domain.Artifact) {
	t.Helper()
	ctx := context.Background()
	bundle, err := f.w.InputBundle(ctx, source.Run)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "work")
	if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(source.Run.Base), work); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(work, "src", filename), []byte("synthetic partial work\n"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, work, "synthetic business result", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "artifact.bundle")
	if _, err = f.g.CreateBundle(ctx, work, gitops.OID(source.Run.Base), head, path); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ar, err := f.s.UploadArtifact(ctx, f.node, source.Run.ID, file)
	if err != nil {
		t.Fatal(err)
	}
	return head, ar
}

func TestDeliveryBlockedSnapshotOriginalHostContinuation(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	source := deliveryFixtureClaim(t, f, "source")
	head, ar := deliveryFixtureArtifact(t, f, source, "blocked.txt")
	zero, change := 0, 1
	req := domain.CompleteRequest{Generation: source.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "blocked", DiagnosticCode: "environment_unready", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &change, ArtifactState: "uploaded", RemainingItems: []string{"implementation", "tests"}}}
	raw, err := f.s.Complete(ctx, f.node, "blocked", source.Run.ID, req)
	r := itDecode[domain.Run](t, raw, err)
	snap := f.snapshot(t)
	task := snap.Tasks[0]
	if r.State != "succeeded" || len(snap.Candidates) != 0 || task.DeliveryOutcome == nil || task.DeliveryOutcome.Outcome != "blocked" || task.DeliveryOutcome.ArtifactState != "accepted" || task.DeliveryOutcome.ArtifactID != ar.ID || task.DeliveryOutcome.OriginalNodeID != f.node.NodeID || task.Repairs != source.Task.Repairs || task.Retries != source.Task.Retries || task.CurrentRunID != "" {
		t.Fatal(snap)
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "generic-resume", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); err == nil {
		t.Fatal("generic resume bypassed delivery gate")
	}
	p, err := f.s.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.ProjectAction(ctx, f.owner, "project-pause", "pause", domain.VersionRequest{ExpectedVersion: p.Version})
	p = itDecode[domain.Project](t, raw, err)
	in := domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: r.ID, ExpectedHead: string(head), Reason: "Owner restored original environment"}
	if _, err = f.w.ResumeDelivery(ctx, f.owner, "resume-paused", task.ID, in); err == nil {
		t.Fatal("paused project resumed")
	}
	raw, err = f.s.ProjectAction(ctx, f.owner, "project-resume", "resume", domain.VersionRequest{ExpectedVersion: p.Version})
	_ = itDecode[domain.Project](t, raw, err)
	task = f.snapshot(t).Tasks[0]
	in.ExpectedVersion = task.Version
	raw, err = f.w.ResumeDelivery(ctx, f.owner, "resume-explicit", task.ID, in)
	resumed := itDecode[domain.Task](t, raw, err)
	raw, err = f.w.ResumeDelivery(ctx, f.owner, "resume-explicit", task.ID, in)
	replayed := itDecode[domain.Task](t, raw, err)
	if resumed.Version != replayed.Version || resumed.Repairs != task.Repairs || resumed.Retries != task.Retries || resumed.DeliveryOutcome.ResumeDigest == "" {
		t.Fatal(resumed, replayed)
	}
	pairRaw, err := f.s.CreatePairing(ctx, f.owner, "pair-other", "Other runner")
	pair := itDecode[map[string]string](t, pairRaw, err)
	reg, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "Other runner", Platform: "test", Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.s.Authenticate(ctx, reg.Token)
	if err != nil {
		t.Fatal(err)
	}
	claim := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, FixedHandoffVersion: domain.FixedHandoffVersion, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion, Capabilities: recoveryCapabilities("codex")}
	main, err := f.w.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, other, "other-must-not-claim", claim, main)
	if got := itDecode[*domain.Assignment](t, raw, err); got != nil {
		t.Fatal("wrong node received original snapshot", got)
	}
	next := deliveryFixtureClaim(t, f, "next")
	if next.Task.ID != task.ID || next.Run.NodeID != source.Run.NodeID || next.Run.Base != string(head) || next.Run.Generation != source.Run.Generation+1 || next.Run.FixedHandoffDigest == "" || next.Run.DeliveryBase != source.Run.Base {
		t.Fatal(next)
	}
	bundle, err := f.w.InputBundle(ctx, next.Run)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "restored")
	if err = f.g.CloneSnapshot(ctx, bundle, head, work); err != nil {
		t.Fatal(err)
	}
	actual, err := f.g.MaterializedDigest(ctx, work, head)
	if err != nil || actual != next.Run.FixedHandoffDigest {
		t.Fatal(actual, err)
	}
	if got, err := os.ReadFile(filepath.Join(work, "src", "blocked.txt")); err != nil || string(got) != "synthetic partial work\n" {
		t.Fatal(string(got), err)
	}
}

func TestDeliveryMissingExplicitResultDoesNotCreateCandidate(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	source := deliveryFixtureClaim(t, f, "source")
	head, ar := deliveryFixtureArtifact(t, f, source, "uncertain.txt")
	raw, err := f.s.Complete(ctx, f.node, "unknown", source.Run.ID, domain.CompleteRequest{Generation: source.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID})
	r := itDecode[domain.Run](t, raw, err)
	snap := f.snapshot(t)
	if r.State != "succeeded" || len(snap.Candidates) != 0 || snap.Tasks[0].DeliveryOutcome == nil || snap.Tasks[0].DeliveryOutcome.Outcome != "needs_verification" || !snap.Tasks[0].DeliveryOutcome.Holding {
		t.Fatal(snap)
	}
}
func TestTypedDocumentDeliveryAndImplementationMissingTestReport(t *testing.T) {
	for _, kind := range []string{"document", "implementation"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			f := newITFixture(t)
			old := f.snapshot(t).Tasks[0]
			if _, err := f.s.TaskAction(ctx, f.owner, "cancel-old", old.ID, "cancel", domain.VersionRequest{ExpectedVersion: old.Version}); err != nil {
				t.Fatal(err)
			}
			raw, err := f.s.CreateTask(ctx, f.owner, "typed", domain.Task{Title: "Typed deliverable", Description: "Produce agreed deliverable", Acceptance: "Independent review of exact result", ArtifactType: kind, AllowedPaths: []string{"src/**"}, Tool: "codex", BudgetSeconds: 14400, MaxRunSeconds: 3600})
			task := itDecode[domain.Task](t, raw, err)
			raw, err = f.s.TaskAction(ctx, f.owner, "approve-typed", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version})
			_ = itDecode[domain.Task](t, raw, err)
			source := deliveryFixtureClaim(t, f, "typed-claim")
			if source.Task.ArtifactType != kind {
				t.Fatal(source.Task)
			}
			head, ar := deliveryFixtureArtifact(t, f, source, "feature.txt")
			zero, change := 0, 1
			report := &domain.DeliveryOutcomeReport{Outcome: "delivered", DiagnosticCode: "agent_reported_delivered", RemainingItems: []string{}, ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &change, ArtifactState: "uploaded"}
			if kind == "implementation" {
				report.Outcome = "needs_verification"
				report.DiagnosticCode = "agent_uncertain"
				report.RemainingItems = []string{"tests"}
			}
			raw, err = f.s.Complete(ctx, f.node, "report-typed", source.Run.ID, domain.CompleteRequest{Generation: source.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: report})
			_ = itDecode[domain.Run](t, raw, err)
			if kind == "document" {
				for i := 0; i < 2; i++ {
					if err = f.w.Tick(ctx); err != nil {
						t.Fatal(err)
					}
				}
				f.reviewAndValidate(t)
			}
			snap := f.snapshot(t)
			var final domain.Task
			for _, x := range snap.Tasks {
				if x.ID == task.ID {
					final = x
				}
			}
			if final.DeliveryOutcome == nil {
				t.Fatal(final)
			}
			if kind == "document" {
				if final.DeliveryOutcome.Outcome != "delivered" || final.DeliveryOutcome.NeedsOwnerVerification {
					t.Fatal(final.DeliveryOutcome)
				}
			} else {
				if final.DeliveryOutcome.Outcome != "needs_verification" || !final.DeliveryOutcome.Holding || final.DeliveryOutcome.ArtifactState != "accepted" || len(snap.Candidates) != 0 {
					t.Fatal(final.DeliveryOutcome)
				}
				_ = f.w.Tick(ctx)
				main, err := f.g.Query(ctx, f.remote, "refs/heads/main")
				if err != nil || main != f.b {
					t.Fatal("implementation without test evidence published", main, err)
				}
			}
		})
	}
}

func TestDeliveryPausedGrantAndRestartCannotReplay(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	source := deliveryFixtureClaim(t, f, "source")
	head, ar := deliveryFixtureArtifact(t, f, source, "partial.txt")
	zero, change := 0, 1
	report := &domain.DeliveryOutcomeReport{Outcome: "partial", DiagnosticCode: "explicit_partial", RemainingItems: []string{"tests"}, ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &change, ArtifactState: "uploaded"}
	raw, err := f.s.Complete(ctx, f.node, "partial", source.Run.ID, domain.CompleteRequest{Generation: source.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: ar.ID, DeliveryOutcome: report})
	_ = itDecode[domain.Run](t, raw, err)
	task := f.snapshot(t).Tasks[0]
	in := domain.DeliveryResumeRequest{ExpectedVersion: task.Version, SourceRunID: source.Run.ID, ExpectedHead: string(head), Reason: "Owner confirms original workspace repaired"}
	raw, err = f.w.ResumeDelivery(ctx, f.owner, "resume", task.ID, in)
	_ = itDecode[domain.Task](t, raw, err)
	p, err := f.s.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.ProjectAction(ctx, f.owner, "pause", "pause", domain.VersionRequest{ExpectedVersion: p.Version})
	p = itDecode[domain.Project](t, raw, err)
	if err = f.s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f.s = New(db, f.s.Dir)
	f.w.Service = f.s
	after := f.snapshot(t)
	got := after.Tasks[0].DeliveryOutcome
	if !after.Project.Paused || got == nil || got.ResumeAuthorized || !got.Holding || got.ArtifactID != ar.ID || got.Head != string(head) || got.Outcome != "partial" || len(after.Candidates) != 0 {
		t.Fatal(after)
	}
	raw, err = f.s.ProjectAction(ctx, f.owner, "resume-project", "resume", domain.VersionRequest{ExpectedVersion: p.Version})
	_ = itDecode[domain.Project](t, raw, err)
	main, err := f.w.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, FixedHandoffVersion: domain.FixedHandoffVersion, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion, Capabilities: recoveryCapabilities("codex")}
	raw, err = f.s.Claim(ctx, f.node, "no-replay", req, main)
	if a := itDecode[*domain.Assignment](t, raw, err); a != nil {
		t.Fatal("paused grant replayed", a)
	}
}
