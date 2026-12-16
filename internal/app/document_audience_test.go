package app

import (
	"errors"
	"slices"
	"testing"

	"coordica/internal/domain"
)

func TestDocumentGenerationRestrictedAudience(t *testing.T) {
	f, _, sources := documentProject(t)
	ctx := t.Context()
	chat, _ := chatFixture(t, f)
	raw, err := (DocumentReviews{f.s}).Generate(ctx, f.owner, "generate", generateInput(t, f, sources[0]))
	queued := decodeTest[domain.PlanningRun](t, raw, err)
	worker := PlanningWorker{Service: f.s}
	run, _, _, err := worker.reserve(ctx)
	if err != nil || run.ID != queued.ID || !documentRun(run) {
		t.Fatalf("reserve document generation: %v", err)
	}
	out := PlanningOutcome{Generation: run.Generation, DocumentVersion: run.DocumentVersion, TreeStopped: false}
	bindPlanningOutcome(&out, run)
	if err := worker.record(ctx, run, out); err != nil {
		t.Fatal(err)
	}

	snapshot := f.snapshot(t)
	var decisionID string
	for _, d := range snapshot.Decisions {
		if d.SourceKind == "planning_run" && d.SourceID == run.ID && d.Kind == "unknown_live" && d.Status == "open" {
			decisionID = d.ID
		}
	}
	if decisionID == "" {
		t.Fatal("missing Owner stop decision")
	}
	for kind, id := range map[string]string{"planning_run": run.ID, "decision": decisionID} {
		if !slices.ContainsFunc(snapshot.Blocks, func(b domain.BlockItem) bool { return b.Kind == kind && b.ObjectID == id }) {
			t.Fatalf("missing Owner block for %s", kind)
		}
		if _, err := f.s.ChatItem(ctx, chat, domain.ChatItemQuery{Kind: "blocks", ID: id}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("chat block for %s: %v", kind, err)
		}
	}

	activities := LeaderActivities{Service: f.s}
	query := domain.LeaderActivityQuery{Kind: "planning", ID: run.ID, Limit: 10}
	page, err := activities.Read(ctx, f.owner, query)
	if err != nil || len(page.Executions) != 1 || page.Executions[0].State != "unknown_live" {
		t.Fatalf("Owner activity missing: %v", err)
	}
	if _, err := activities.Read(ctx, chat, query); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("private activity by ID: %v", err)
	}
	page, err = activities.Read(ctx, chat, domain.LeaderActivityQuery{Limit: 10})
	if err != nil || len(page.Executions) != 1 || page.Executions[0].Ref.ID != snapshot.PlanningRuns[0].ID {
		t.Errorf("chat inventory must retain only the ordinary evaluation: %v", err)
	}

	anchor := domain.WorkAnchor{Kind: "project", ID: snapshot.Project.ID}
	ref := domain.WorkReference{Kind: "decision", ID: decisionID}
	owner := workContextTest(t, f, f.owner, anchor, ref).References[0]
	if !owner.Available || owner.Reference.ID != decisionID || owner.State != "open" {
		t.Fatal("Owner decision evidence missing")
	}
	fact := workContextTest(t, f, chat, anchor, ref).References[0]
	if fact.Available || fact.State != "unavailable" || fact.Text != "" || fact.Reference.Stamp != "" {
		t.Error("chat could resolve the document decision")
	}
}
