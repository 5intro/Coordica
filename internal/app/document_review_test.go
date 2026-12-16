package app

import (
	"bytes"
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func documentProject(t *testing.T) (*serviceFixture, domain.PlanningDocument, []domain.Requirement) {
	t.Helper()
	f, goal, result := planningFixture(t, true)
	var sources []domain.Requirement
	for _, title := range []string{"导出格式", "空行处理", "文件命名"} {
		b, err := f.s.CreateRequirement(t.Context(), f.owner, ID("req_"), domain.Requirement{
			Title: title, Body: title + "：保留用户填写的中文和换行。"})
		source := decodeTest[domain.Requirement](t, b, err)
		goal.RequirementIDs = append(goal.RequirementIDs, source.ID)
		sources = append(sources, source)
	}
	b, err := f.s.SavePlanning(t.Context(), f.owner, "docs-goal", domain.PlanningSaveRequest{ExpectedVersion: goal.Version, Document: goal})
	goal = decodeTest[domain.PlanningDocument](t, b, err)
	b, err = f.s.AuthorizePlanning(t.Context(), f.owner, "docs-admit", domain.VersionRequest{ExpectedVersion: goal.Version})
	goal = decodeTest[domain.PlanningDocument](t, b, err)
	scheduleTest(t, f, goal, "first-leader")
	w := PlanningWorker{Service: f.s, Executor: resultExecutor(result)}
	if err := w.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	goal = *f.snapshot(t).PlanningDocument
	if goal.Status != "admitted" {
		t.Fatal("expected a genuinely admitted goal")
	}
	return f, goal, sources
}

// The in-process adapter is test-only. Neither the browser nor a model receives
// the run-scoped callback. The separate formatter fixture receives only stdin.
func runDocumentLeader(t *testing.T, f *serviceFixture, goal domain.PlanningDocument, run func(documentDelegation)) domain.PlanningRun {
	t.Helper()
	plan := scheduleTest(t, f, goal, ID("plan_test_"))
	called := false
	w := PlanningWorker{Service: f.s, Executor: planningExecFunc(func(ctx context.Context, _, _ string) (PlanningOutcome, error) {
		called = true
		run(ctx.Value(documentDelegationKey{}).(documentDelegation))
		return PlanningOutcome{TreeStopped: true,
			Output: `{"reply":"ok","ready":true,"missing_items":[],"clarifications":[],"scopes":[],"major_decisions":[],"tasks":[]}`}, nil
	})}
	if err := w.Tick(t.Context()); err != nil || !called {
		t.Fatalf("ordinary Leader execution missing: %v", err)
	}
	return plan
}

func readDocuments(t *testing.T, f *serviceFixture) domain.DocumentProposals {
	t.Helper()
	d, err := (DocumentReviews{f.s}).Read(t.Context(), f.owner)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func proposeSupplement(t *testing.T, f *serviceFixture, goal domain.PlanningDocument, source domain.Requirement) domain.DocumentProposal {
	t.Helper()
	plan := runDocumentLeader(t, f, goal, func(submit documentDelegation) {
		err := submit(source.ID, 1, func(data []byte) (documentDraft, error) {
			out := runDocsFormatterFixture(t, data)
			if out.Use != "current_reference" || out.ProposedSource.Body != source.Body ||
				out.ProposedSource.ID != source.ID || !out.ProposalOnly || bytes.Contains(data, []byte("Implement source")) {
				t.Fatal("formatter did not receive the single selected current source")
			}
			return documentDraft{InputDigest: out.InputSHA256, Title: "补充" + out.ProposedSource.Title, Body: out.ProposedSource.Body,
				Reason: "让验收人能核对导出行为", Impact: "仅补充交接说明"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := submit(source.ID, 1, forbiddenFormatter(t)); err == nil {
			t.Fatal("the same execution delegated twice")
		}
	})
	page := readDocuments(t, f)
	if len(page.Proposals) == 0 {
		t.Fatal("missing proposal")
	}
	p := page.Proposals[0]
	if p.State != "pending" || !p.Current || p.LeaderRunID != plan.ID || p.LeaderGeneration != plan.Generation ||
		p.LeaderAttempt != plan.Attempt || p.BaselineDigest != plan.BaselineDigest || p.Source.ID != source.ID {
		t.Fatalf("unexpected proposal %#v", p)
	}
	return p
}

func forbiddenFormatter(t *testing.T) func([]byte) (documentDraft, error) {
	return func([]byte) (documentDraft, error) {
		t.Fatal("formatter received unauthorized input")
		return documentDraft{}, nil
	}
}

func documentRequest(p domain.DocumentProposal, action string) domain.DocumentProposalDecisionRequest {
	return domain.DocumentProposalDecisionRequest{ProjectID: p.ProjectID, ProposalID: p.ID, Digest: p.Digest, ExpectedVersion: p.Version, Action: action}
}

func TestDocumentReviewColdReplayAndLiveTask(t *testing.T) {
	f, goal, sources := documentProject(t)
	assign := f.claim(t, "in-flight")
	if assign == nil {
		t.Fatal("need an active task")
	}
	first := proposeSupplement(t, f, goal, sources[0])
	second := proposeSupplement(t, f, goal, sources[1])
	before := f.snapshot(t)
	reviews := DocumentReviews{f.s}
	ctx := t.Context()
	in := documentRequest(first, "accept")
	receipt, err := reviews.Decide(ctx, f.owner, "accept-doc", in)
	p := decodeTest[domain.DocumentProposal](t, receipt, err)
	if p.State != "accepted" || p.Decision.DocumentVersion != 1 || p.Decision.ActorID != f.owner.ID || p.Digest != first.Digest {
		t.Fatal("missing exact supplement receipt")
	}
	if _, err = reviews.Decide(ctx, f.owner, "conflicting", documentRequest(second, "accept")); err == nil {
		t.Fatal("superseded document version accepted")
	}
	ret, err := reviews.Decide(ctx, f.owner, "return-doc", documentRequest(second, "return"))
	returned := decodeTest[domain.DocumentProposal](t, ret, err)
	if returned.State != "returned" || returned.Decision.DocumentVersion != 0 {
		t.Fatal("return advanced the supplement version")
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
	f.s.Now = func() time.Time { return f.now }
	reviews = DocumentReviews{f.s}
	changed := db.Changes()
	replay, err := reviews.Decide(ctx, f.owner, "accept-doc", in)
	if err != nil || !bytes.Equal(replay, receipt) {
		t.Fatal("lost exact decision receipt on restart")
	}
	if _, err = reviews.Decide(ctx, f.node, "accept-doc", in); err == nil {
		t.Fatal("node replayed owner decision")
	}
	if _, err = reviews.Decide(ctx, f.owner, "new-key", in); err == nil {
		t.Fatal("redecided a terminal proposal")
	}
	d := readDocuments(t, f)
	if len(d.Proposals) != 2 || d.DocumentVersion != 1 || !reflect.DeepEqual(d.Proposals, []domain.DocumentProposal{returned, p}) {
		t.Fatal("cold document history mismatch")
	}
	select {
	case <-changed:
		t.Fatal("replay or navigation mutated the store")
	default:
	}
	after := f.snapshot(t)
	for name, pair := range map[string][2]any{
		"project": {before.Project, after.Project}, "initialization": {before.Initialization, after.Initialization},
		"goal": {before.PlanningDocument, after.PlanningDocument}, "tasks": {before.Tasks, after.Tasks},
		"runs": {before.Runs, after.Runs}, "requirements": {before.Requirements, after.Requirements},
	} {
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Errorf("review changed %s", name)
		}
	}
	if len(after.Runs) != 1 || after.Runs[0].ID != assign.Run.ID ||
		len(after.Events) != len(before.Events)+2 || !strings.HasPrefix(after.Events[0].Kind, "document.") {
		t.Fatal("review stopped, dispatched or duplicated task effects")
	}
}

func TestDocumentReviewFailedEvaluationPreservesPreviousDraft(t *testing.T) {
	f, goal, sources := documentProject(t)
	p := proposeSupplement(t, f, goal, sources[0])
	scheduleTest(t, f, goal, "later")
	w := PlanningWorker{Service: f.s, Executor: planningExecFunc(func(ctx context.Context, _, _ string) (PlanningOutcome, error) {
		submit := ctx.Value(documentDelegationKey{}).(documentDelegation)
		err := submit(sources[0].ID, 1, func(data []byte) (documentDraft, error) {
			return documentDraft{InputDigest: Hash(string(data)), Title: "Later", Body: "Not ready", Reason: "Later", Impact: "None"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if history := readDocuments(t, f); len(history.Proposals) != 1 || !history.Proposals[0].Current {
			t.Fatal("unfinished attempt displaced original")
		}
		return PlanningOutcome{TreeStopped: true, Error: "synthetic failure"}, nil
	})}
	if err := w.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := (DocumentReviews{f.s}).Decide(t.Context(), f.owner, "original", documentRequest(p, "accept")); err != nil {
		t.Fatal(err)
	}
	history := readDocuments(t, f)
	if history.DocumentVersion != 1 || len(history.Proposals) != 1 || history.Proposals[0].ID != p.ID {
		t.Fatal("failed attempt displaced original")
	}
}
