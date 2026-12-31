package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestTaskScopeValidationSameRulesForCreateEditAndApprove(t *testing.T) {
	ctx := context.Background()
	s, a, _ := initFixture(t)
	project, _ := s.Project(ctx)
	if _, e := s.UpdateProjectPolicy(ctx, a, "add-protection", domain.ProjectPolicyRequest{ExpectedVersion: project.Version, Checks: project.Checks, ProtectedPaths: append(project.ProtectedPaths, "tests/private/secret.txt")}); e != nil {
		t.Fatal(e)
	}
	requestInit(t, s, a, "existing")
	analysis := initResult(t, s, true)
	analysis.Baseline.AllowedRoots = []string{"src", "tests"}
	current := analyzeInit(t, s, a, analysis)
	if _, e := s.ConfirmInitialization(ctx, a, "confirm", domain.InitializationConfirm{ExpectedVersion: current.Version, Digest: current.Digest}); e != nil {
		t.Fatal(e)
	}
	p, _ := s.Project(ctx)
	if !p.Paused {
		t.Fatal("fixture must remain paused")
	}
	cases := []struct{ path, category string }{
		{"tests/widget*.test.ts", "syntax"}, {"tests/*/widget.test.ts", "syntax"}, {"tests/widget.test.ts", ""}, {"tests/widget..test.ts", "syntax"}, {"tests/../widget.test.ts", "syntax"},
		{"tests/组件 空格/" + strings.Repeat("a", 160) + ".test.ts", ""}, {"tests/public/**", ""}, {"tests/**", "protected"},
		{"tests/private/**", "protected"}, {"docs/file.md", "outside"}, {"../private", "syntax"}, {`C:\temp\widget.test.ts`, "syntax"},
		{"tests/file.txt:stream", "syntax"}, {"tests//widget.ts", "syntax"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := domain.Task{Title: "Fixture", Description: "Fixture", Acceptance: "Fixture", Tool: "codex", AllowedPaths: []string{"src/**", tc.path}}
			raw, e := s.CreateTask(ctx, a, ID("create"), req)
			if tc.category == "" {
				task := decodeTest[domain.Task](t, raw, e)
				if _, e = s.TaskAction(ctx, a, ID("approve"), task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); e != nil {
					t.Fatal(e)
				}
				return
			}
			assertScopeIssue := func(e error) {
				t.Helper()
				var problem *domain.ScopePathError
				if !errors.As(e, &problem) || problem.Issue.Category != tc.category || problem.Issue.Line != 2 || problem.Issue.Path != tc.path {
					t.Fatalf("wrong diagnosis %v", e)
				}
			}
			assertScopeIssue(e)
			// Seed the exact old draft as persisted before the stricter create boundary.
			legacy := req
			legacy.ID = ID("legacy")
			legacy.Version = 1
			legacy.State = "draft"
			legacy.AuthorizationVersion = 1
			if e = s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("task", legacy.ID, legacy) }); e != nil {
				t.Fatal(e)
			}
			snap, e := s.Snapshot(ctx, a)
			if e != nil || snap.TaskScopeIssues[legacy.ID].Path != tc.path {
				t.Fatal(snap.TaskScopeIssues, e)
			}
			beforeRuns := len(snap.Runs)
			_, e = s.TaskAction(ctx, a, ID("approve"), legacy.ID, "approve", domain.VersionRequest{ExpectedVersion: legacy.Version})
			assertScopeIssue(e)
			_, e = s.Scope(ctx, a, ID("scope"), legacy.ID, domain.ScopeRequest{ExpectedVersion: legacy.Version, AllowedPaths: legacy.AllowedPaths, Reason: "bad"})
			assertScopeIssue(e)
			after, e := s.Snapshot(ctx, a)
			if e != nil || len(after.Runs) != beforeRuns {
				t.Fatal(e)
			}
			for _, task := range after.Tasks {
				if task.ID == legacy.ID && !reflect.DeepEqual(task, legacy) {
					t.Fatal("rejected action altered old draft")
				}
			}
			raw, e = s.Scope(ctx, a, ID("correct"), legacy.ID, domain.ScopeRequest{ExpectedVersion: legacy.Version, AllowedPaths: []string{"src/**", "tests/widget.test.ts"}, Reason: "correct explicit file"})
			fixed := decodeTest[domain.Task](t, raw, e)
			if fixed.ApprovedVersion != 0 || fixed.State != "draft" || fixed.CurrentRunID != "" || fixed.WorkShareID != legacy.WorkShareID || fixed.CodexPilotNodeID != legacy.CodexPilotNodeID {
				t.Fatal("correction changed approval, Run, or share", fixed)
			}
			p, _ := s.Project(ctx)
			if !p.Paused {
				t.Fatal("correction resumed project")
			}
			raw, e = s.TaskAction(ctx, a, ID("approve"), fixed.ID, "approve", domain.VersionRequest{ExpectedVersion: fixed.Version})
			approved := decodeTest[domain.Task](t, raw, e)
			if approved.State != "ready" || approved.ApprovedVersion == 0 || approved.CurrentRunID != "" {
				t.Fatal(approved)
			}
			p, _ = s.Project(ctx)
			if !p.Paused {
				t.Fatal("approval resumed project")
			}
		})
	}
	raw, e := s.CreatePairing(ctx, a, "pair", "test node")
	pair := decodeTest[map[string]any](t, raw, e)
	registered, e := s.Register(ctx, domain.RegisterRequest{Code: pair["code"].(string), Name: "test node", Platform: "windows", Capacity: 1})
	if e != nil {
		t.Fatal(e)
	}
	node, e := s.Authenticate(ctx, registered.Token)
	if e != nil {
		t.Fatal(e)
	}
	data, e := s.Claim(ctx, node, "paused-claim", domain.ClaimRequest{Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true}}}, strings.Repeat("a", 40))
	if e != nil || string(data) != "null" {
		t.Fatal("paused project allowed claim", string(data), e)
	}
	after, e := s.Snapshot(ctx, a)
	if e != nil || len(after.Runs) != 0 {
		t.Fatal("approval generated a Run", e)
	}
}
func TestTaskScopeProtectedDiagnosis(t *testing.T) {
	issue := taskScopeIssue([]string{"src/**", "tests/private/**"}, []string{"src", "tests"}, nil, []string{"tests/private/secret.txt"})
	if issue == nil || issue.Category != "protected" || issue.Line != 2 || issue.Path != "tests/private/**" {
		t.Fatal(issue)
	}
}
