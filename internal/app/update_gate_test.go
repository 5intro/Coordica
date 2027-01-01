package app

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestUpdateReadyRequiresPausedAndPositiveStoppedReceipts(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, dir)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatalf("empty center %v", err)
	}
	put := func(kind, id string, value any) {
		t.Helper()
		if e := db.Update(t.Context(), func(tx *store.Tx) error { return tx.Put(kind, id, value) }); e != nil {
			t.Fatal(e)
		}
	}
	project := domain.Project{ID: "project"}
	put("project", "project", project)
	if err = s.UpdateReady(t.Context()); err == nil {
		t.Fatal("unpaused project accepted")
	}
	project.Paused = true
	put("project", "project", project)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatal(err)
	}
	run := domain.Run{ID: "run", State: "lost"}
	put("run", "run", run)
	if err = s.UpdateReady(t.Context()); err == nil {
		t.Fatal("unknown stopped process accepted")
	}
	run.Quiescent = true
	put("run", "run", run)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatal(err)
	}
	op := domain.InitializationOperation{ID: "init", State: "unknown_live"}
	put("initialization_operation", "init", op)
	if err = s.UpdateReady(t.Context()); err == nil {
		t.Fatal("unknown initialization accepted")
	}
	op.State = "completed"
	op.Settled = true
	op.TreeStopped = true
	put("initialization_operation", "init", op)
	if err = s.UpdateReady(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateReadinessStationaryCandidatesAndWitness(t *testing.T) {
	ctx := t.Context()
	for _, state := range []string{"accepted", "ready_to_land", "mixed"} {
		t.Run(state, func(t *testing.T) {
			f := newITFixture(t)
			if state == "accepted" {
				f.implementUntilHandoff(t, "src/first.txt", false)
			} else {
				f.implement(t, "src/feature.txt")
				f.reviewAndValidate(t)
			}
			if state == "mixed" {
				raw, e := f.s.CreateTask(ctx, f.owner, "second-update-fixture", domain.Task{Title: "Second", Description: "Other work", Acceptance: "Adds second", AllowedPaths: []string{"src/**"}, Tool: "codex", BudgetSeconds: 14400, MaxRunSeconds: 3600, MaxRepairs: 2, MaxRetries: 2})
				task := itDecode[domain.Task](t, raw, e)
				if _, e = f.s.TaskAction(ctx, f.owner, "approve-second-update", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); e != nil {
					t.Fatal(e)
				}
				f.implementUntilHandoff(t, "src/second.txt", false)
			}
			project, e := f.s.Project(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.s.ProjectAction(ctx, f.owner, "pause-update", "pause", domain.VersionRequest{ExpectedVersion: project.Version}); e != nil {
				t.Fatal(e)
			}
			before := f.snapshot(t)
			blocked := f.s.UpdateReadiness(ctx, "download", false, true)
			if blocked.Ready || len(blocked.Blockers) == 0 || blocked.Blockers[0].Code != "supervisor_backup_unverified" {
				t.Fatalf("legacy supervisor did not block exact candidate %+v", blocked)
			}
			ready := f.s.UpdateReadiness(ctx, "download", true, true)
			if !ready.Ready || len(ready.Notices) != len(before.Candidates) {
				t.Fatalf("stationary candidate incorrectly blocked %+v", ready)
			}
			if e = f.s.UpdateReady(ctx, true); e != nil {
				t.Fatal(e)
			}
			old := strings.Repeat("a", 40)
			next := strings.Repeat("b", 40)
			if e = f.s.WriteUpdateWitness(ctx, old, next); e != nil {
				t.Fatal(e)
			}
			// Reopen actual on-disk database before boot admission. The witness
			// must survive restart with exact raw records, not silently rewrite them.
			if e = f.s.DB.Close(); e != nil {
				t.Fatal(e)
			}
			db, e := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			f.s.DB = db
			if e = f.s.VerifyUpdateWitness(ctx, next, false); e != nil {
				t.Fatal(e)
			}
			if e = f.s.RecoverCenter(ctx); e != nil {
				t.Fatal(e)
			}
			if e = f.s.VerifyUpdateWitness(ctx, next, true); e != nil {
				t.Fatal(e)
			}
			after := f.snapshot(t)
			if !after.Project.Paused || !reflect.DeepEqual(before.Candidates, after.Candidates) || !reflect.DeepEqual(before.Tasks, after.Tasks) || !reflect.DeepEqual(before.Runs, after.Runs) || !reflect.DeepEqual(before.Nodes, after.Nodes) {
				t.Fatal("upgrade witness altered paused task authority/history")
			}
			actual, e := f.g.Query(ctx, f.remote, "refs/heads/main")
			if e != nil || actual != f.b {
				t.Fatal("remote write occurred", actual, e)
			}
		})
	}
}

func TestUpdateReadinessDoesNotPermitUnknownOrCorruptCandidate(t *testing.T) {
	ctx := t.Context()
	f := newITFixture(t)
	f.implementUntilHandoff(t, "src/feature.txt", false)
	p, e := f.s.Project(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ProjectAction(ctx, f.owner, "pause-update", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); e != nil {
		t.Fatal(e)
	}
	c := f.candidate(t)
	// A lost remote intent and missing material must both remain visible.
	e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		in := domain.Intent{ID: "op_unknown_fixture", CandidateID: c.ID, Expected: c.Base, Desired: c.Head, State: "unknown"}
		if e := tx.Put("intent", in.ID, in); e != nil {
			return e
		}
		return tx.Delete("candidate_artifact", c.ID)
	})
	if e != nil {
		t.Fatal(e)
	}
	r := f.s.UpdateReadiness(ctx, "activation", true, true)
	if r.Ready {
		t.Fatal("unknown write or corrupt candidate allowed")
	}
	codes := map[string]bool{}
	for _, b := range r.Blockers {
		codes[b.Code] = true
	}
	if !codes["publication_intent_unreconciled"] || !codes["candidate_material_missing"] || codes["project_not_paused"] {
		t.Fatalf("missing actionable blockers %+v", r)
	}
}

func TestUpdateWitnessChangedAuthorizationFailsStartupAndRetainsEvidence(t *testing.T) {
	ctx := t.Context()
	f := newITFixture(t)
	f.implementUntilHandoff(t, "src/feature.txt", false)
	p, e := f.s.Project(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ProjectAction(ctx, f.owner, "pause-witness", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); e != nil {
		t.Fatal(e)
	}
	old, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if e = f.s.WriteUpdateWitness(ctx, old, next); e != nil {
		t.Fatal(e)
	}
	before := f.candidate(t)
	if e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var task domain.Task
		if e := tx.Get("task", before.TaskID, &task); e != nil {
			return e
		}
		task.AuthorizationVersion++
		return tx.Put("task", task.ID, task)
	}); e != nil {
		t.Fatal(e)
	}
	if e = f.s.VerifyUpdateWitness(ctx, next, true); e == nil {
		t.Fatal("changed startup authorization admitted")
	}
	if _, exists, e := f.s.readUpdateWitness(); e != nil || !exists {
		t.Fatal("failed witness was discarded", e)
	}
	if !reflect.DeepEqual(before, f.candidate(t)) {
		t.Fatal("blocked witness modified fixed candidate")
	}
}

func TestUpdateReadinessPreservesHeldDeliveryWithoutCandidate(t *testing.T) {
	ctx := t.Context()
	f := newITFixture(t)
	source := deliveryFixtureClaim(t, f, "held-update")
	head, artifact := deliveryFixtureArtifact(t, f, source, "held-update.txt")
	zero, change := 0, 1
	_, e := f.s.Complete(ctx, f.node, "hold-delivery", source.Run.ID, domain.CompleteRequest{Generation: source.Run.Generation, Status: "succeeded", Quiescent: true, Head: string(head), ArtifactID: artifact.ID, DeliveryOutcome: &domain.DeliveryOutcomeReport{Outcome: "partial", DiagnosticCode: "explicit_partial", ProcessState: "stopped", ProcessExitCode: &zero, ChangedFiles: &change, ArtifactState: "uploaded", RemainingItems: []string{"tests"}}})
	if e != nil {
		t.Fatal(e)
	}
	p, e := f.s.Project(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ProjectAction(ctx, f.owner, "pause-held", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); e != nil {
		t.Fatal(e)
	}
	before := f.snapshot(t)
	if len(before.Candidates) != 0 || before.Tasks[0].DeliveryOutcome == nil || !before.Tasks[0].DeliveryOutcome.Holding {
		t.Fatal("held fixture not created")
	}
	old := f.s.UpdateReadiness(ctx, "download", false, true)
	if old.Ready || len(old.Blockers) != 1 || old.Blockers[0].Code != "supervisor_backup_unverified" {
		t.Fatalf("held outcome bypassed old supervisor gate: %+v", old)
	}
	ready := f.s.UpdateReadiness(ctx, "activation", true, true)
	if !ready.Ready || len(ready.Notices) != 1 || ready.Notices[0].Code != "delivery_outcome_preserved" {
		t.Fatalf("stopped accepted held outcome blocked: %+v", ready)
	}
	first, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if e = f.s.WriteUpdateWitness(ctx, first, next); e != nil {
		t.Fatal(e)
	}
	if e = f.s.DB.Close(); e != nil {
		t.Fatal(e)
	}
	db, e := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	f.s.DB = db
	if e = f.s.VerifyUpdateWitness(ctx, next, true); e != nil {
		t.Fatal(e)
	}
	after := f.snapshot(t)
	if !after.Project.Paused || !reflect.DeepEqual(before.Tasks, after.Tasks) || !reflect.DeepEqual(before.Runs, after.Runs) || len(after.Candidates) != 0 {
		t.Fatal("held snapshot mutated across reboot")
	}
	if e = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete("artifact", artifact.ID) }); e != nil {
		t.Fatal(e)
	}
	missing := f.s.UpdateReadiness(ctx, "activation", true, true)
	if missing.Ready || len(missing.Blockers) != 1 || missing.Blockers[0].Code != "delivery_outcome_material_missing" {
		t.Fatalf("missing held artifact allowed %+v", missing)
	}
}
