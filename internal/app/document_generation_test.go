package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func generateInput(t *testing.T, f *serviceFixture, source domain.Requirement) domain.DocumentGenerationRequest {
	t.Helper()
	snapshot := f.snapshot(t)
	goal, b := snapshot.PlanningDocument, snapshot.Initialization
	ref := workContextTest(t, f, f.owner, domain.WorkAnchor{Kind: "requirement", ID: source.ID}).Current.Reference
	return domain.DocumentGenerationRequest{ProjectID: snapshot.Project.ID, GoalVersion: goal.Version, AuthorizationVersion: goal.AuthorizationVersion,
		AutomationVersion: snapshot.Automation.Version, BaselineVersion: b.ApprovedVersion, BaselineDigest: b.ApprovedDigest,
		BaseDocumentVersion: readDocuments(t, f).DocumentVersion, Source: ref}
}

type documentExecutor func(context.Context, string, string, func(int) error) (PlanningOutcome, error)

func (execute documentExecutor) Execute(ctx context.Context, dir, prompt string, started func(int) error) (PlanningOutcome, error) {
	return execute(ctx, dir, prompt, started)
}

func documentResult(t *testing.T, prompt string, source domain.Requirement) PlanningOutcome {
	t.Helper()
	var input docsRequirementEnvelope
	var received domain.RequirementContext
	if !strings.HasPrefix(prompt, documentInstructions) || json.Unmarshal([]byte(strings.TrimPrefix(prompt, documentInstructions)), &input) != nil ||
		json.Unmarshal(input.Requirement, &received) != nil || input.Manifest.Records != 1 || input.Use != "current_reference" ||
		received.ID != source.ID || received.Body != source.Body || input.Manifest.SHA256 != Hash(string(input.Requirement)) {
		t.Fatal("Leader did not receive the exact selected requirement")
	}
	data, err := json.Marshal(domain.DocumentInstructions{Title: "记录格式", SourceSHA256: input.Manifest.SHA256,
		Summary: "保留换行", Excerpt: "保留用户填写的中文", Reason: "明确验收", Impact: "仅补充说明"})
	if err != nil {
		t.Fatal(err)
	}
	return PlanningOutcome{Output: string(data), TreeStopped: true, SessionID: "fixture", ElapsedSeconds: 2}
}

func TestDocumentGenerationOnlyFinalizesOnePendingDraft(t *testing.T) {
	f, _, sources := documentProject(t)
	if f.claim(t, "active") == nil {
		t.Fatal("need in-flight work")
	}
	before := f.snapshot(t)
	ctx := t.Context()
	in := generateInput(t, f, sources[0])
	reviews := DocumentReviews{f.s}
	first, err := reviews.Generate(ctx, f.owner, "make", in)
	queued := decodeTest[domain.PlanningRun](t, first, err)
	if queued.State != "queued" || !documentRun(queued) || queued.Leader.Tool != before.Automation.LeaderTool {
		t.Fatal("wrong queue receipt")
	}
	if _, err = reviews.Generate(ctx, f.owner, "second", in); err == nil {
		t.Fatal("duplicate scheduling")
	}
	launches := 0
	w := PlanningWorker{Service: f.s, Executor: documentExecutor(func(ctx context.Context, dir, prompt string, started func(int) error) (PlanningOutcome, error) {
		launches++
		if files, e := os.ReadDir(dir); e != nil || len(files) > 0 || strings.Contains(prompt, sources[1].Body) ||
			strings.Contains(prompt, "Implement source") || strings.Contains(prompt, "Evaluate") || ctx.Value(documentDelegationKey{}) != nil {
			t.Fatal("unexpected planning materials or authority")
		}
		if err := started(177); err != nil {
			t.Fatal(err)
		}
		if len(readDocuments(t, f).Proposals) != 0 {
			t.Fatal("visible before settlement")
		}
		return documentResult(t, prompt, sources[0]), nil
	})}
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	after := f.snapshot(t)
	last := after.PlanningRuns[len(after.PlanningRuns)-1]
	docs := readDocuments(t, f)
	if last.ID != queued.ID || last.State != "succeeded" || !last.TreeStopped || !last.Settled || last.ProcessID != 177 ||
		last.ElapsedSeconds != 2 || last.PendingResult != nil || len(docs.Proposals) != 1 || docs.DocumentVersion != 0 {
		t.Fatalf("unexpected outcome %s %s, proposals %d", last.State, last.Detail, len(docs.Proposals))
	}
	p := docs.Proposals[0]
	if !p.Current || p.State != "pending" || p.LeaderRunID != last.ID || !matchesDocumentOrigin(p, last) ||
		!strings.Contains(p.Body, "保留用户填写的中文") || p.Decision != nil {
		t.Fatal("wrong document receipt")
	}
	expected := *before.PlanningDocument
	expected.UsedSeconds += 2
	expected.PlanningUsedSeconds += 2
	if !reflect.DeepEqual(expected, *after.PlanningDocument) || after.Project.UsedSeconds != before.Project.UsedSeconds+2 ||
		before.Project.ReservedSeconds != after.Project.ReservedSeconds || !reflect.DeepEqual(before.LeaderMessages, after.LeaderMessages) ||
		!reflect.DeepEqual(before.Initialization, after.Initialization) || !reflect.DeepEqual(before.Runs, after.Runs) ||
		!reflect.DeepEqual(before.Tasks, after.Tasks) || !reflect.DeepEqual(before.Requirements, after.Requirements) {
		t.Fatal("unexpected side effects outside the single metered planning operation")
	}
	if err = f.s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f.s = New(db, f.s.Dir)
	reviews.Service, w.Service = f.s, f.s
	if err = w.reconcile(ctx, true); err != nil {
		t.Fatal(err)
	}
	replay, err := reviews.Generate(ctx, f.owner, "make", in)
	if err != nil || !bytes.Equal(first, replay) {
		t.Fatal("lost operation receipt", err)
	}
	if _, err = reviews.Generate(ctx, f.owner, "new-key", in); err == nil {
		t.Fatal("duplicate on pending proposal")
	}
	if launches != 1 || !reflect.DeepEqual(docs, readDocuments(t, f)) || len(f.snapshot(t).PlanningRuns) != len(after.PlanningRuns) {
		t.Fatal("restart changed the proposal or scheduled another run")
	}
}

func TestDocumentGenerationRequiresCurrentOwnerChoice(t *testing.T) {
	f, _, sources := documentProject(t)
	ctx := t.Context()
	api := DocumentReviews{f.s}
	in := generateInput(t, f, sources[0])
	for _, alter := range []func(*domain.DocumentGenerationRequest){
		func(r *domain.DocumentGenerationRequest) { r.ProjectID = "other" },
		func(r *domain.DocumentGenerationRequest) { r.Source.Revision++ },
		func(r *domain.DocumentGenerationRequest) { r.Source.ID = sources[1].ID },
		func(r *domain.DocumentGenerationRequest) { r.Source.Stamp = Hash("another-store") },
		func(r *domain.DocumentGenerationRequest) { r.GoalVersion++ },
		func(r *domain.DocumentGenerationRequest) { r.AutomationVersion++ },
		func(r *domain.DocumentGenerationRequest) { r.AuthorizationVersion++ },
		func(r *domain.DocumentGenerationRequest) { r.BaselineDigest = Hash("another") },
		func(r *domain.DocumentGenerationRequest) { r.BaseDocumentVersion++ },
	} {
		wrong := in
		alter(&wrong)
		if _, err := api.Generate(ctx, f.owner, ID("wrong_"), wrong); err == nil {
			t.Fatal("invalid authorization")
		}
	}
	if _, err := api.Generate(ctx, f.node, "node", in); err == nil {
		t.Fatal("node authorized Leader")
	}
	other, _, _ := documentProject(t)
	if _, err := (DocumentReviews{other.s}).Generate(ctx, other.owner, "cross", in); err == nil {
		t.Fatal("cross-store request")
	}
	raw, err := f.s.CreateRequirement(ctx, f.owner, "unselected", domain.Requirement{Title: "Other", Body: "Out of goal"})
	unselected := decodeTest[domain.Requirement](t, raw, err)
	if _, err = api.Generate(ctx, f.owner, "unselected-doc", generateInput(t, f, unselected)); err == nil {
		t.Fatal("unauthorized source")
	}
	if len(f.snapshot(t).PlanningRuns) != 1 {
		t.Fatal("invalid request queued work")
	}
}

func TestDocumentGenerationNoDeliveryAfterLossOfAuthority(t *testing.T) {
	for _, condition := range []string{"revise", "cancel", "expired", "epoch", "document", "settings", "no_start",
		"no_session", "alias", "bad_digest", "false_quote", "tasks", "unknown", "late_stop"} {
		t.Run(condition, func(t *testing.T) {
			f, goal, sources := documentProject(t)
			ctx := t.Context()
			api := DocumentReviews{f.s}
			in := generateInput(t, f, sources[0])
			raw, err := api.Generate(ctx, f.owner, "generate", in)
			queued := decodeTest[domain.PlanningRun](t, raw, err)
			var expired atomic.Bool
			f.s.Now = func() time.Time {
				if expired.Load() {
					return f.now.Add(24 * time.Hour)
				}
				return f.now
			}
			w := PlanningWorker{Service: f.s, Executor: documentExecutor(func(_ context.Context, _, prompt string, started func(int) error) (PlanningOutcome, error) {
				if condition != "no_start" {
					if e := started(172); e != nil {
						t.Fatal(e)
					}
				}
				out := documentResult(t, prompt, sources[0])
				var changeErr error
				switch condition {
				case "revise":
					reviseDocumentRequirement(t, f, sources[0])
				case "cancel":
					_, changeErr = f.s.CancelPlanning(ctx, f.owner, "cancel", domain.VersionRequest{ExpectedVersion: goal.Version})
				case "expired":
					expired.Store(true)
				case "epoch":
					changeErr = f.s.DB.Update(ctx, store.RenewCoordinationEpoch)
				case "document":
					changeErr = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("document_version", in.ProjectID, int64(1)) })
				case "settings":
					settings := f.snapshot(t).Automation
					settings.PlanningMaxRetries = 0
					_, changeErr = f.s.ConfigureAutomation(ctx, f.owner, "new-settings", domain.AutomationRequest{ExpectedVersion: settings.Version, Settings: settings})
				case "bad_digest":
					out.Output = strings.Replace(out.Output, queued.DocumentBinding.Source.ContentDigest, Hash("wrong"), 1)
				case "no_session":
					out.SessionID = ""
				case "alias":
					out.Output = strings.TrimSuffix(out.Output, "}") + `,"Summary":"substituted"}`
				case "false_quote":
					out.Output = strings.Replace(out.Output, "保留用户填写的中文", "不在原文中", 1)
				case "tasks":
					out.Output = strings.TrimSuffix(out.Output, "}") + `,"tasks":[]}`
				case "unknown", "late_stop":
					out.TreeStopped = false
				}
				if changeErr != nil {
					t.Fatal(changeErr)
				}
				return out, nil
			})}
			if err = w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			runs := f.snapshot(t).PlanningRuns
			last := runs[len(runs)-1]
			if len(runs) != 2 || last.ID != queued.ID || !last.Settled || last.State == "succeeded" {
				t.Fatal("unsafe outcome", last.State)
			}
			if condition == "unknown" || condition == "late_stop" {
				checkDocumentStopBarrier(t, f, &w, last, condition == "late_stop")
			}
			if len(readDocuments(t, f).Proposals) != 0 {
				t.Fatal("late or invalid result produced a proposal")
			}
		})
	}
}

func TestDocumentGenerationBlocksBeforeExecution(t *testing.T) {
	for _, kind := range []string{"budget", "withdraw", "cancel", "scope"} {
		t.Run(kind, func(t *testing.T) {
			f, goal, sources := documentProject(t)
			ctx := t.Context()
			if kind == "budget" {
				settings := f.snapshot(t).Automation
				settings.EnforceTimeLimits = true
				settings.PlanningBudgetSeconds = goal.PlanningUsedSeconds
				settings.PlanningTimeoutSeconds = goal.PlanningUsedSeconds
				_, err := f.s.ConfigureAutomation(ctx, f.owner, "budget", domain.AutomationRequest{Settings: settings, ExpectedVersion: settings.Version})
				if err != nil {
					t.Fatal(err)
				}
			}
			api := DocumentReviews{f.s}
			in := generateInput(t, f, sources[0])
			_, err := api.Generate(ctx, f.owner, "draft", in)
			if kind == "budget" {
				if err == nil || len(f.snapshot(t).PlanningRuns) != 1 {
					t.Fatal("scheduled with no allowance")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "withdraw":
				_, err = f.s.EditRequirement(ctx, f.owner, "withdraw", sources[0].ID, "withdraw",
					domain.RequirementEdit{ExpectedVersion: sources[0].Version, Reason: "不再采用"})
			case "cancel":
				_, err = f.s.CancelPlanning(ctx, f.owner, "cancel", domain.VersionRequest{ExpectedVersion: in.GoalVersion})
			case "scope":
				err = f.s.DB.Update(ctx, store.RenewCoordinationEpoch)
			}
			if err != nil {
				t.Fatal(err)
			}
			worker := PlanningWorker{Service: f.s}
			r, _, _, err := worker.reserve(ctx)
			if err != nil || r.ID != "" || f.snapshot(t).PlanningRuns[1].GrantSeconds != 0 {
				t.Fatal("unexpected execution after withdrawal", r.ID, err)
			}
		})
	}
}

func TestDocumentGenerationRestartValidatesBoundReceipt(t *testing.T) {
	for _, fault := range []string{"exact", "changed_grant", "expired"} {
		t.Run(fault, func(t *testing.T) {
			f, _, sources := documentProject(t)
			ctx := t.Context()
			if _, err := (DocumentReviews{f.s}).Generate(ctx, f.owner, "draft", generateInput(t, f, sources[0])); err != nil {
				t.Fatal(err)
			}
			w := PlanningWorker{Service: f.s, Executor: documentExecutor(func(_ context.Context, _, prompt string, started func(int) error) (PlanningOutcome, error) {
				if err := started(371); err != nil {
					t.Fatal(err)
				}
				return documentResult(t, prompt, sources[0]), nil
			})}
			r, _, _, err := w.reserve(ctx)
			if err != nil {
				t.Fatal(err)
			}
			prompt, err := w.documentPrompt(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			out, err := executePlanningLeader(ctx, &w, r, t.TempDir(), prompt)
			if err != nil {
				t.Fatal(err)
			}
			out.Generation, out.DocumentVersion, out.FinishedAt = r.Generation, r.DocumentVersion, f.now
			bindPlanningOutcome(&out, r)
			if fault == "changed_grant" {
				out.DocumentGrant = Hash("old")
			}
			if fault == "expired" {
				f.now = r.Deadline
			}
			b, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(filepath.Dir(w.receipt(r.ID)), 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(w.receipt(r.ID), b, 0600); err != nil {
				t.Fatal(err)
			}
			w.Executor = nil // Crash after the receipt file but before database settlement.
			for i := 0; i < 2; i++ {
				if err = w.reconcile(ctx, true); err != nil {
					t.Fatal(err)
				}
			}
			after := f.snapshot(t)
			count := len(readDocuments(t, f).Proposals)
			if len(after.PlanningRuns) != 2 || after.PlanningDocument.PlanningReservedSeconds != 0 {
				t.Fatal("recovery retried or failed to settle")
			}
			if fault == "exact" {
				if count != 1 || after.PlanningRuns[1].State != "succeeded" {
					t.Fatal("exact receipt not applied once")
				}
			} else if count != 0 || after.PlanningRuns[1].State == "succeeded" {
				t.Fatal("stale receipt applied")
			}
		})
	}
}

func checkDocumentStopBarrier(t *testing.T, f *serviceFixture, w *PlanningWorker, last domain.PlanningRun, late bool) {
	t.Helper()
	if last.State != "unknown_live" || last.TreeStopped || last.ElapsedSeconds != last.GrantSeconds {
		t.Fatal("unknown stop not retained")
	}
	if late {
		out := PlanningOutcome{Generation: last.Generation, DocumentVersion: last.DocumentVersion, TreeStopped: true}
		bindPlanningOutcome(&out, last)
		if err := w.record(t.Context(), last, out); err != nil {
			t.Fatal(err)
		}
		if f.snapshot(t).PlanningRuns[1].State != "stopped" {
			t.Fatal("missing late stop")
		}
	} else {
		t.Cleanup(func() { os.RemoveAll(last.WorkingDirectory) })
	}
}
