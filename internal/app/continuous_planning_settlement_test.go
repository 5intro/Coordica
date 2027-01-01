package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// A queued continuous event has not reserved any planning seconds or
// launched any executable. Rejecting it must also settle that event, without
// opening any process-stop or accounting barrier.
func TestContinuousPlanningStaleBeforeReserveDoesNotBlockUpdate(t *testing.T) {
	for _, mode := range []string{"revoked", "new_acceptance_plan", "recovered_legacy_stale"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f, grant := continuousFixture(t)
			w := &PlanningWorker{Service: f.s}
			if err := w.queueContinuousPlanning(ctx); err != nil {
				t.Fatal(err)
			}
			before := continuousRuns(t, f)
			if len(before) != 1 || before[0].State != "queued" {
				t.Fatal(before)
			}
			initial := f.snapshot(t)
			switch mode {
			case "revoked":
				disabled := false
				_, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "revoke-queued", grant.WorkShareID, domain.ContinuousPlanningAuthorizationRequest{Enabled: &disabled, ExpectedVersion: grant.Version, Reason: "Owner revoked before reservation"})
				if err != nil {
					t.Fatal(err)
				}
			case "new_acceptance_plan":
				saveContinuousFormalPlan(t, f, grant, "new-plan-before-reserve", "New condition", 0)
			case "recovered_legacy_stale":
				// Exact historical persisted shape of the old pre-reserve
				// rejection branch. There is no launch, reservation or result.
				r := before[0]
				r.State, r.Detail, r.Version = "stale", "old pre-reserve rejection", r.Version+1
				if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("planning_run", r.ID, r) }); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			w.Executor = planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
				calls++
				t.Error("stale planning invoked executor")
				return PlanningOutcome{}, nil
			})
			if mode != "recovered_legacy_stale" {
				if err := w.Tick(ctx); err != nil {
					t.Fatal(err)
				}
				rs := continuousRuns(t, f)
				if len(rs) != 1 || rs[0].State != "stale" || !rs[0].Settled || !rs[0].TreeStopped {
					t.Fatalf("stale never-launched event not settled: %+v", rs)
				}
			}
			// A real Service recreation on the same database exercises the
			// startup reconciliation, not merely repeating an in-memory tick.
			dir := f.s.Dir
			if err := f.s.DB.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(filepath.Join(dir, "coordica.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			f.s = New(db, dir)
			f.s.Now = func() time.Time { return f.now }
			w.Service = f.s
			if err = w.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			rs := continuousRuns(t, f)
			if len(rs) != 1 || rs[0].ID != before[0].ID || rs[0].State != "stale" || !rs[0].Settled || !rs[0].TreeStopped || rs[0].GrantSeconds != 0 || rs[0].ElapsedSeconds != 0 || !rs[0].StartedAt.IsZero() || rs[0].ProcessID != 0 || rs[0].WorkingDirectory != "" || len(rs[0].TaskIDs) != 0 {
				t.Fatalf("invalid recovered history %+v", rs)
			}
			after := f.snapshot(t)
			if calls != 0 || after.Project.UsedSeconds != initial.Project.UsedSeconds || after.Project.ReservedSeconds != initial.Project.ReservedSeconds || after.PlanningDocument.UsedSeconds != initial.PlanningDocument.UsedSeconds || after.PlanningDocument.ReservedSeconds != initial.PlanningDocument.ReservedSeconds || len(after.Tasks) != len(initial.Tasks) || len(after.Runs) != len(initial.Runs) {
				t.Fatal("stale event charged budget or started new work")
			}
			if _, err = f.s.ProjectAction(ctx, f.owner, "pause-update", "pause", domain.VersionRequest{ExpectedVersion: after.Project.Version}); err != nil {
				t.Fatal(err)
			}
			ready := f.s.UpdateReadiness(ctx, "offline_maintenance", true, true)
			if !ready.Ready {
				t.Fatalf("never-launched event still blocks update: %+v", ready.Blockers)
			}
			if err = w.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			if again := continuousRuns(t, f); len(again) != 1 || again[0].Version != rs[0].Version {
				t.Fatal("settlement not idempotent", again)
			}
		})
	}
}

func TestContinuousPlanningRecoveryDoesNotSettleUncertainExecution(t *testing.T) {
	for _, mode := range []string{"reserved", "started", "process", "workspace", "session", "adapter", "receipt", "unknown_live"} {
		t.Run(mode, func(t *testing.T) {
			f, _ := continuousFixture(t)
			ctx := context.Background()
			w := &PlanningWorker{Service: f.s}
			if err := w.queueContinuousPlanning(ctx); err != nil {
				t.Fatal(err)
			}
			r := continuousRuns(t, f)[0]
			r.State = "stale"
			r.Version++
			switch mode {
			case "reserved":
				r.GrantSeconds = 20
			case "started":
				r.StartedAt = f.now
			case "process":
				r.ProcessID = 12345
			case "workspace":
				r.WorkingDirectory = "unknown-execution"
			case "session":
				r.SessionID = "unknown"
			case "adapter":
				r.ExecutionAdapter = "unknown"
			case "receipt":
				if err := os.MkdirAll(filepath.Dir(w.receipt(r.ID)), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(w.receipt(r.ID), []byte("unknown historical receipt"), 0600); err != nil {
					t.Fatal(err)
				}
			case "unknown_live":
				r.State = "unknown_live"
			}
			if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("planning_run", r.ID, r) }); err != nil {
				t.Fatal(err)
			}
			if err := w.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			current := continuousRuns(t, f)[0]
			if current.Settled || current.TreeStopped {
				t.Fatalf("unknown execution settled: %+v", current)
			}
			// No mutation of real running/unknown stop semantics.
			seen := false
			for _, issue := range f.s.UpdateReadiness(ctx, "offline_maintenance", true, true).Blockers {
				if issue.Code == "leader_unsettled" {
					seen = true
				}
			}
			if !seen {
				t.Fatal("uncertain planning no longer blocks maintenance")
			}
		})
	}
}

func TestOtherQueuedPlanningRejectionsSettleWithoutLaunch(t *testing.T) {
	for _, mode := range []string{"ordinary_stale", "ordinary_budget", "document_stale", "consultation_stale", "consultation_timeout"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			f, goal, _ := planningFixture(t, true)
			var queued domain.PlanningRun
			var e error
			switch mode {
			case "ordinary_stale", "ordinary_budget":
				queued = scheduleTest(t, f, goal, "ordinary")
				if e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					d, e := goalDocument(tx)
					if e != nil {
						return e
					}
					if mode == "ordinary_stale" {
						d.Version++
					} else {
						d.UsedSeconds = d.BudgetSeconds
					}
					return tx.Put("planning_document", "current", d)
				}); e != nil {
					t.Fatal(e)
				}
			case "document_stale":
				var sources []domain.Requirement
				f, _, sources = documentProject(t)
				raw, e := (DocumentReviews{f.s}).Generate(ctx, f.owner, "generate-draft", generateInput(t, f, sources[0]))
				queued = decodeTest[domain.PlanningRun](t, raw, e)
				if e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					settings, e := automation(tx)
					if e != nil {
						return e
					}
					settings.Version++
					return tx.Put("automation", "current", settings)
				}); e != nil {
					t.Fatal(e)
				}
			case "consultation_stale", "consultation_timeout":
				a, _ := chatFixture(t, f)
				q := consultTest(t, f, a, goal.Version, "request", "consultation")
				if e = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("planning_run", q.RunID, &queued) }); e != nil {
					t.Fatal(e)
				}
				if e = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					if mode == "consultation_timeout" {
						settings, e := automation(tx)
						if e != nil {
							return e
						}
						settings.PlanningTimeoutSeconds = 0
						return tx.Put("automation", "current", settings)
					}
					d, e := goalDocument(tx)
					if e != nil {
						return e
					}
					d.Version++
					return tx.Put("planning_document", "current", d)
				}); e != nil {
					t.Fatal(e)
				}
			}
			initial := f.snapshot(t)
			w := &PlanningWorker{Service: f.s, Executor: planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
				t.Fatal("unexpected execution")
				return PlanningOutcome{}, nil
			})}
			if e = w.Tick(ctx); e != nil {
				t.Fatal(e)
			}
			var run domain.PlanningRun
			if e = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("planning_run", queued.ID, &run) }); e != nil {
				t.Fatal(e)
			}
			if run.State != "stale" && run.State != "blocked" || !run.Settled || !run.TreeStopped || !planningHasNoExecution(run) {
				t.Fatalf("queued rejection not settled %+v", run)
			}
			after := f.snapshot(t)
			if after.Project.UsedSeconds != initial.Project.UsedSeconds || after.Project.ReservedSeconds != initial.Project.ReservedSeconds || after.PlanningDocument.UsedSeconds != initial.PlanningDocument.UsedSeconds || after.PlanningDocument.ReservedSeconds != initial.PlanningDocument.ReservedSeconds {
				t.Fatal("charged unstarted planning")
			}
			if _, e = f.s.ProjectAction(ctx, f.owner, "pause-update", "pause", domain.VersionRequest{ExpectedVersion: after.Project.Version}); e != nil {
				t.Fatal(e)
			}
			for _, issue := range f.s.UpdateReadiness(ctx, "offline_maintenance", true, true).Blockers {
				if issue.Code == "leader_unsettled" {
					t.Fatal(issue)
				}
			}
		})
	}
}

// Once reservation really succeeds, restart cannot reinterpret it as a
// pre-reservation rejection, even though no durable execution receipt exists.
func TestContinuousPlanningReservedRecoveryStillRequiresStopEvidence(t *testing.T) {
	f, _ := continuousFixture(t)
	ctx := t.Context()
	w := &PlanningWorker{Service: f.s}
	if err := w.queueContinuousPlanning(ctx); err != nil {
		t.Fatal(err)
	}
	r, _, _, err := w.reserve(ctx)
	if err != nil || r.ID == "" || r.State != "running" || r.GrantSeconds <= 0 {
		t.Fatal(r, err)
	}
	if err = w.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	after := continuousRuns(t, f)[0]
	if after.ID != r.ID || after.State != "unknown_live" || after.TreeStopped || !after.Settled || after.ElapsedSeconds != r.GrantSeconds {
		t.Fatalf("reserved unknown process lost conservative settlement: %+v", after)
	}
	blocked := false
	for _, issue := range f.s.UpdateReadiness(ctx, "offline_maintenance", true, true).Blockers {
		if issue.Code == "leader_unsettled" {
			blocked = true
		}
	}
	if !blocked {
		t.Fatal("missing real stop receipt no longer blocks update")
	}
}
