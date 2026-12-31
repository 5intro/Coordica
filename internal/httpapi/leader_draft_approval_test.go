package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"coordica/internal/domain"
)

func TestManualDraftApprovalHTTPUsesExistingOwnerPlanningEndpoint(t *testing.T) {
	ctx := t.Context()
	f := newBoundaryFixture(t)
	owner, err := f.server.Service.Authenticate(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	s := f.server.Service
	if _, err = s.CreateProject(ctx, owner, "project", domain.Project{Name: "draft-review", RepositoryURL: s.Dir, TargetBranch: "main", Checks: []domain.Check{{Name: "check", Command: "git", Args: []string{"status"}, TimeoutSeconds: 10}}}); err != nil {
		t.Fatal(err)
	}
	seedHTTPBaseline(t, s)
	raw, err := s.CreateRequirement(ctx, owner, "requirement", domain.Requirement{Title: "Feature", Body: "Build feature"})
	if err != nil {
		t.Fatal(err)
	}
	var req domain.Requirement
	if err = json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	raw, err = s.SavePlanning(ctx, owner, "goal", domain.PlanningSaveRequest{Document: domain.PlanningDocument{
		Objective: "Feature", NonGoals: "No external changes", Acceptance: "Tests pass", Architecture: "Go", DirectoryOutline: "src", RequirementIDs: []string{req.ID}, AllowedRoots: []string{"src"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var goal domain.PlanningDocument
	if err = json.Unmarshal(raw, &goal); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthorizePlanning(ctx, owner, "goal-authorize", domain.VersionRequest{ExpectedVersion: goal.Version}); err != nil {
		t.Fatal(err)
	}
	settings := domain.DefaultAutomationSettings()
	settings.Enabled = true
	if _, err = s.ConfigureAutomation(ctx, owner, "master-auto", domain.AutomationRequest{ExpectedVersion: settings.Version, Settings: settings}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConfigureTaskApprovalAutomation(ctx, owner, "delegate", domain.TaskApprovalAutomationRequest{ExpectedVersion: settings.Version + 1, Enabled: &settings.Enabled}); err != nil {
		t.Fatal(err)
	}
	raw, err = s.CreateTask(ctx, owner, "manual-draft", domain.Task{Title: "Manual feature", Description: "Implement", Acceptance: "Test", Tool: "codex", AllowedPaths: []string{"src/feature.go"}, RequirementIDs: []string{req.ID}})
	if err != nil {
		t.Fatal(err)
	}
	var task domain.Task
	if err = json.Unmarshal(raw, &task); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(domain.PlanningMessageRequest{ExpectedVersion: goal.Version, Text: "Evaluate fixed draft", DraftApprovalTargets: []domain.DraftApprovalRequestTarget{{TaskID: task.ID, ExpectedVersion: task.Version, ExpectedAuthorizationVersion: task.AuthorizationVersion}}})
	if err != nil {
		t.Fatal(err)
	}
	const route = "/api/v1/planning/evaluate"
	if w := boundaryRequest(f.server.RunnerHandler(), "POST", route, f.owner, string(b)); w.Code != http.StatusNotFound {
		t.Fatal("remote assessment route exposed", w.Code)
	}
	if w := boundaryRequest(f.server.AdminHandler(), "POST", route, f.node.Token, string(b)); w.Code != http.StatusForbidden {
		t.Fatal("node scheduled Owner assessment", w.Code)
	}
	w := boundaryRequest(f.server.AdminHandler(), "POST", route, f.owner, string(b))
	var run domain.PlanningRun
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &run) != nil || run.State != "queued" || !run.DraftApprovalExplicit || len(run.DraftApprovalTargets) != 1 {
		t.Fatal("existing evaluation did not queue exact target", w.Code, w.Body.String())
	}
	target := run.DraftApprovalTargets[0]
	if target.TaskID != task.ID || target.TaskVersion != task.Version || target.AuthorizationVersion != task.AuthorizationVersion || len(target.ContractDigest) != 64 {
		t.Fatal("draft target not pinned", target)
	}
	snapshot, err := s.Snapshot(ctx, owner)
	if err != nil || len(snapshot.Tasks) != 1 || snapshot.Tasks[0].State != "draft" || snapshot.Tasks[0].LeaderApproval != nil || len(snapshot.Runs) != 0 {
		t.Fatal("HTTP request bypassed actual Leader execution", err, snapshot.Tasks)
	}
}
