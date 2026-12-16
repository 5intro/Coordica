package app

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

func sampleImport() domain.RequirementImport {
	return domain.RequirementImport{
		ProjectID: "project", Filename: "原始说明.md", Title: "日程", Body: "仅显示工作日。",
		ContentBase64: base64.StdEncoding.EncodeToString([]byte("\ufeff原稿仅供核对\r\n")),
	}
}

func TestRequirementImportKeepsOriginalSeparateFromBoundInterview(t *testing.T) {
	s, owner, source := initFixture(t)
	source.RevisionErr = gitops.ErrUnborn
	ctx, files, in := t.Context(), RequirementOriginals{s}, sampleImport()
	raw, err := files.Import(ctx, owner, "import", in)
	r := decodeTest[domain.Requirement](t, raw, err)
	fact, err := (Coordination{s}).Context(ctx, owner, domain.WorkContextQuery{
		Anchor: domain.WorkAnchor{Kind: "requirement", ID: r.ID}, Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := domain.InitializationRequest{Kind: "new", SourceRequirement: &fact.Current.Reference}
	raw, err = s.RequestInitialization(ctx, owner, "start", start)
	opened := decodeTest[domain.Initialization](t, raw, err)
	outcome := readyBoundInterview(t, s, opened)
	worker := InitializationWorker{Service: s, Executor: planningExecFunc(func(_ context.Context, _ string, prompt string) (PlanningOutcome, error) {
		if !strings.Contains(prompt, in.Body) || strings.Contains(prompt, "原稿仅供核对") || strings.Contains(prompt, in.ContentBase64) {
			t.Fatal("interview must use the edited requirement, without the private attachment")
		}
		return outcome, nil
	})}
	if err := worker.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	ready, err := s.Initialization(ctx, owner)
	if err != nil || ready.Status != "awaiting_owner" || ready.SourceRequirement == nil ||
		ready.SourceRequirement.ID != r.ID || ready.SourceRequirement.ContentRevision != 1 {
		t.Fatal("missing revision 1 binding", err)
	}
	edit := domain.RequirementEdit{ExpectedVersion: 1, Reason: "范围调整", Title: r.Title, Body: "显示全周。"}
	if _, err := s.EditRequirement(ctx, owner, "revise", r.ID, "revise", edit); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RequestInitialization(ctx, owner, "start", start); !errors.Is(err, errInitializationRequirement) {
		t.Fatalf("accepted superseded input: %v", err)
	}
	confirm := domain.InitializationConfirm{ExpectedVersion: ready.Version, Digest: ready.Digest}
	if _, err := s.ConfirmInitialization(ctx, owner, "confirm", confirm); !errors.Is(err, errInitializationRequirement) {
		t.Fatalf("accepted stale confirmation: %v", err)
	}
	download, err := files.Read(ctx, owner, r.ID)
	if err != nil || download.ContentBase64 != in.ContentBase64 || download.Original.ContentRevision != 1 {
		t.Fatal("the new revision changed the original file", err)
	}
	detail, err := s.RequirementDetail(ctx, owner, r.ID, 0)
	if err != nil || len(detail.Revisions) != 2 || detail.Revisions[1].Requirement.Body != in.Body || detail.Requirement.Body != edit.Body {
		t.Fatal("requirement history did not retain distinct revision bodies", err)
	}
	snap, err := s.Snapshot(ctx, owner)
	if err != nil || snap.Initialization.ApprovedVersion != 0 || len(snap.Tasks)+len(snap.Runs) != 0 {
		t.Fatal("unexpected approval or work", err)
	}
}

func TestRequirementImportDoesNotQueueAnAdmittedGoal(t *testing.T) {
	f, goal, result := planningFixture(t, true)
	result.Tasks = []domain.TaskProposal{}
	scheduleTest(t, f, goal, "admit")
	worker := &PlanningWorker{Service: f.s, Executor: resultExecutor(result)}
	if err := worker.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := f.snapshot(t)
	if before.PlanningDocument.Status != "admitted" || !before.Automation.Enabled {
		t.Fatal("fixture did not enable planning")
	}
	input, files := sampleImport(), RequirementOriginals{f.s}
	raw, err := files.Import(t.Context(), f.owner, "file", input)
	imported := decodeTest[domain.Requirement](t, raw, err)
	if len(requirementDetail(t, f, imported.ID).Changes) != 0 {
		t.Fatal("import queued a planning request")
	}
	after := f.snapshot(t)
	if len(after.Tasks) != len(before.Tasks) || len(after.Runs) != len(before.Runs) || len(after.PlanningRuns) != len(before.PlanningRuns) {
		t.Fatal("import started work")
	}
	raw, err = f.s.CreateRequirement(t.Context(), f.owner, "ordinary", domain.Requirement{Title: input.Title, Body: input.Body})
	ordinary := decodeTest[domain.Requirement](t, raw, err)
	detail := requirementDetail(t, f, ordinary.ID)
	if detail.Original != nil || len(detail.Changes) != 1 || detail.Changes[0].State != "queued" {
		t.Fatal("ordinary goal intake changed")
	}
	if _, err := files.Read(t.Context(), f.owner, ordinary.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("ordinary requirement unexpectedly has a file", err)
	}
}
