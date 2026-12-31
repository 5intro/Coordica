package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func businessFact(head domain.LeaderExecution, kind string) (domain.LeaderBusinessFact, bool) {
	if head.Business != nil {
		for _, f := range head.Business.Facts {
			if f.Kind == kind {
				return f, true
			}
		}
	}
	return domain.LeaderBusinessFact{}, false
}

func TestLeaderBusinessUsesCommittedPlanningRecordsAndFollowsWithoutToolEvents(t *testing.T) {
	f, d, result := planningFixture(t, true)
	result.Reply = "fixture PRIVATE_REPLY /secret/path"
	result.Tasks[0].Title = "fixture PRIVATE_TITLE /secret/path"
	run := scheduleTest(t, f, d, "business")
	activities := LeaderActivities{f.s}
	q := domain.LeaderActivityQuery{Kind: "planning", ID: run.ID, Limit: 100}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	pages := make(chan domain.LeaderActivityPage, 8)
	done := make(chan error, 1)
	go func() {
		done <- activities.Follow(ctx, f.owner, q, func(page domain.LeaderActivityPage) error {
			select {
			case pages <- page:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	var queued domain.LeaderActivityPage
	select {
	case queued = <-pages:
	case <-ctx.Done():
		t.Fatal("initial Leader activity was not delivered")
	}
	h := queued.Executions[0]
	if h.Business == nil || !strings.Contains(h.Business.Summary, "等待处理") {
		t.Fatal("missing actual queued planning state")
	}
	if _, ok := businessFact(h, "recorded_tasks"); ok {
		t.Fatal("queued task invented")
	}
	w := PlanningWorker{Service: f.s, Executor: resultExecutor(result)}
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var final domain.LeaderActivityPage
	for {
		select {
		case page := <-pages:
			head := page.Executions[0]
			if head.State == "succeeded" {
				final = page
				goto finished
			}
		case <-ctx.Done():
			t.Fatal("business state change did not wake stream without tool events")
		}
	}
finished:
	cancel()
	<-done
	h = final.Executions[0]
	proposed, ok := businessFact(h, "proposed_tasks")
	if !ok || proposed.Count != 1 || proposed.ObjectKind != "" {
		t.Fatal("proposal misclassified", proposed)
	}
	tasks, ok := businessFact(h, "recorded_tasks")
	if !ok || tasks.Count != 1 || len(tasks.ObjectIDs) != 1 || tasks.ObjectKind != "task" {
		t.Fatal("committed task missing", tasks)
	}
	var found bool
	for _, task := range f.snapshot(t).Tasks {
		if task.ID == tasks.ObjectIDs[0] && task.Title == result.Tasks[0].Title {
			found = true
		}
	}
	if !found {
		t.Fatal("task ref not from actual center record")
	}
	raw, _ := json.Marshal(final)
	if strings.Contains(string(raw), "PRIVATE_") || strings.Contains(string(raw), "/secret/path") || len(final.Events) != 0 {
		t.Fatal("raw tool/model content entered business projection")
	}
	chat, _ := chatFixture(t, f)
	limited, err := activities.Read(t.Context(), chat, q)
	if err != nil || limited.Executions[0].Business != nil {
		t.Fatal("limited chat audience gained new owner facts", err)
	}
	if _, err = activities.Read(t.Context(), f.node, q); err == nil {
		t.Fatal("node gained Leader data")
	}
}

func TestLeaderBusinessHistoricalAndDiagnosticDoNotBorrowLaterEvidence(t *testing.T) {
	f := newServiceFixture(t)
	ref := activityRun(t, f)
	old := ref
	old.Generation = 1
	old.InputVersion = 2
	ctx := t.Context()
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var r domain.PlanningRun
		if err := tx.Get("planning_run", ref.ID, &r); err != nil {
			return err
		}
		r.State = "unknown_live"
		r.Settled = true
		r.Version = 3
		r.RequirementRevisions = map[string]int64{"req_fixture": 1}
		if err := tx.Put("planning_run", r.ID, r); err != nil {
			return err
		}
		for _, d := range []domain.Decision{
			{ID: "decision_current", SourceKind: "planning_run", SourceID: r.ID, SourceVersion: r.Version, DocumentVersion: r.DocumentVersion, AuthorizationVersion: r.AuthorizationVersion, Status: "open", Evidence: "PRIVATE_DECISION"},
			{ID: "decision_old", SourceKind: "planning_run", SourceID: r.ID, SourceVersion: r.Version - 1, DocumentVersion: r.DocumentVersion, AuthorizationVersion: r.AuthorizationVersion, Status: "open"},
			{ID: "decision_closed", SourceKind: "planning_run", SourceID: r.ID, SourceVersion: r.Version, DocumentVersion: r.DocumentVersion, AuthorizationVersion: r.AuthorizationVersion, Status: "resolved"},
		} {
			if err := tx.Put("decision", d.ID, d); err != nil {
				return err
			}
		}
		return store.AppendLeaderActivity(tx, []domain.LeaderActivityEvent{
			{Execution: old, Key: "private-key", Kind: "tool_completed", Text: "/secret/path PRIVATE_COMMAND"},
			{Execution: ref, Key: "private-key2", Kind: "result_received", Text: "PRIVATE_RESULT"},
		})
	}); err != nil {
		t.Fatal(err)
	}
	activities := LeaderActivities{f.s}
	q := domain.LeaderActivityQuery{Kind: "planning", ID: ref.ID, Generation: ref.Generation, Limit: 100}
	page, err := activities.Read(ctx, f.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	h := page.Executions[0]
	decision, ok := businessFact(h, "open_decisions")
	if h.Business == nil || !strings.Contains(h.Business.Summary, "停止未确认") || !ok || decision.Count != 1 || len(decision.ObjectIDs) != 1 || decision.ObjectIDs[0] != "decision_current" {
		t.Fatal("wrong current decision or execution uncertainty", h)
	}
	if _, ok := businessFact(h, "recorded_result"); ok {
		t.Fatal("tool result treated as committed business outcome")
	}
	if len(page.Events) != 1 || page.Events[0].Priority != "status" {
		t.Fatal("wrong lifecycle priority")
	}
	q.Generation = old.Generation
	historical, err := activities.Read(ctx, f.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	h = historical.Executions[0]
	if h.Business == nil || len(h.Business.Facts) != 0 || !strings.Contains(h.Business.Summary, "不可核实") || len(historical.Events) != 1 || historical.Events[0].Priority != "diagnostic" {
		t.Fatal("historical borrowed latest state", h)
	}
	for _, p := range []domain.LeaderActivityPage{page, historical} {
		raw, _ := json.Marshal(p)
		if strings.Contains(string(raw), "PRIVATE_") || strings.Contains(string(raw), "private-key") || strings.Contains(string(raw), "/secret/path") {
			t.Fatal("unsafe raw event or decision leaked")
		}
	}
}

func TestLeaderBusinessDocumentProposalReferencesExactCenterReceipt(t *testing.T) {
	f, _, sources := documentProject(t)
	ctx := t.Context()
	reviews := DocumentReviews{f.s}
	raw, err := reviews.Generate(ctx, f.owner, "business-doc", generateInput(t, f, sources[0]))
	run := decodeTest[domain.PlanningRun](t, raw, err)
	w := PlanningWorker{Service: f.s, Executor: documentExecutor(func(_ context.Context, _, prompt string, started func(int) error) (PlanningOutcome, error) {
		if err := started(188); err != nil {
			return PlanningOutcome{}, err
		}
		return documentResult(t, prompt, sources[0]), nil
	})}
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	docs := readDocuments(t, f)
	if len(docs.Proposals) != 1 {
		t.Fatal("fixture did not produce proposal")
	}
	proposal := docs.Proposals[0]
	q := domain.LeaderActivityQuery{Kind: "planning", ID: run.ID, Limit: 10}
	activities := LeaderActivities{f.s}
	page, err := activities.Read(ctx, f.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	fact, ok := businessFact(page.Executions[0], "document_proposal")
	if !ok || len(fact.ObjectIDs) != 1 || fact.ObjectIDs[0] != proposal.ID || fact.Count != 1 {
		t.Fatal("actual document receipt missing")
	}
	raw, _ = json.Marshal(page)
	if strings.Contains(string(raw), proposal.Body) || strings.Contains(string(raw), proposal.Title) {
		t.Fatal("document text leaked into activity")
	}
	// A later unrelated generation must not borrow the proposal even when
	// it would have the same deterministic document ID.
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var current domain.PlanningRun
		if err := tx.Get("planning_run", run.ID, &current); err != nil {
			return err
		}
		current.Generation++
		return tx.Put("planning_run", current.ID, current)
	}); err != nil {
		t.Fatal(err)
	}
	page, err = activities.Read(ctx, f.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok = businessFact(page.Executions[0], "document_proposal"); ok {
		t.Fatal("foreign generation borrowed document result")
	}
}
func TestLeaderBusinessProjectionBoundRetainsCountsAndOmitsRawEvents(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		for i := 0; i < 20; i++ {
			id := fmt.Sprintf("plan_bound_%d", i)
			r := domain.PlanningRun{ID: id, Version: 1, Generation: 1, DocumentVersion: 1, State: "running", RequirementRevisions: map[string]int64{}}
			for j := 0; j < 80; j++ {
				r.RequirementRevisions[fmt.Sprintf("req_%d_%d_%s", i, j, strings.Repeat("x", 100))] = 1
			}
			if err := tx.Put("planning_run", id, r); err != nil {
				return err
			}
			for j := 0; j < 5; j++ {
				if err := store.AppendLeaderActivity(tx, []domain.LeaderActivityEvent{{Execution: domain.LeaderExecutionRef{Kind: "planning", ID: id, Generation: 1, InputVersion: 1}, Key: fmt.Sprint(j), Kind: "tool_started", Text: strings.Repeat("PRIVATE", 1000)}}); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	page, err := (LeaderActivities{f.s}).Read(ctx, f.owner, domain.LeaderActivityQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var refs int
	for _, head := range page.Executions {
		if head.Business == nil || len(head.Business.Facts) > maxLeaderBusinessFacts {
			t.Fatal("head facts missing or exceed limit")
		}
		fact, ok := businessFact(head, "input_requirements")
		if !ok || fact.Count != 80 || len(fact.ObjectIDs) > maxLeaderBusinessIDsPerFact {
			t.Fatal("lost actual count or unbounded refs")
		}
		refs += len(fact.ObjectIDs)
	}
	raw, _ := json.Marshal(page)
	if len(page.Executions) != 20 || len(page.Events) != 100 || refs != maxLeaderBusinessIDsPerPage || len(raw) > 512<<10 || strings.Contains(string(raw), "PRIVATE") {
		t.Fatalf("unsafe/unbounded projection: heads=%d events=%d refs=%d bytes=%d", len(page.Executions), len(page.Events), refs, len(raw))
	}
}
