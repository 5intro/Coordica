package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskLifecycleDirectNodeAndRetry(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	other := f.recoveryNode(t, "Node", 2)
	if _, e := f.s.TaskAction(ctx, f.owner, "cancel prior", f.task.ID, "cancel", domain.VersionRequest{ExpectedVersion: f.task.Version}); e != nil {
		t.Fatal(e)
	}
	raw, e := f.s.CreateTask(ctx, f.owner, "new ordinary draft", domain.Task{Title: "Directed", Description: "Work", Acceptance: "Check", AllowedPaths: []string{"src/a"}, Tool: "codex", DevelopmentNodeID: f.node.NodeID, ReviewNodeID: other.NodeID, MaxRunSeconds: 60, MaxRetries: 2, MaxRepairs: 2})
	draft := decodeTest[domain.Task](t, raw, e)
	if draft.DevelopmentNodeID != f.node.NodeID || draft.ReviewNodeID != other.NodeID {
		t.Fatal("draft responsibility lost")
	}
	raw, e = f.s.TaskAction(ctx, f.owner, "approve direct", draft.ID, "approve", domain.VersionRequest{ExpectedVersion: draft.Version})
	task := decodeTest[domain.Task](t, raw, e)
	caps := recoveryCapabilities("codex")
	if got := f.recoveryClaim(t, other, "not my task", caps); got != nil {
		t.Fatal("review node stole development")
	}
	first := f.recoveryClaim(t, f.node, "original run", caps)
	if first == nil || first.Task.ID != task.ID {
		t.Fatal("no initial execution")
	}
	if _, e = f.s.BindTaskRouting(ctx, f.owner, "unsafe move", task.ID, domain.TaskRoutingRequest{ExpectedVersion: first.Task.Version, DevelopmentNodeID: other.NodeID, ReviewNodeID: other.NodeID, Reason: "bad"}); e == nil {
		t.Fatal("live task changed host")
	}
	if _, e = f.s.Complete(ctx, f.node, "failed", first.Run.ID, domain.CompleteRequest{Generation: first.Run.Generation, Status: "transient_failure", Quiescent: true, ElapsedSeconds: 1}); e != nil {
		t.Fatal(e)
	}
	if f.recoveryClaim(t, other, "wrong retry", caps) != nil {
		t.Fatal("other node got retry")
	}
	second := f.recoveryClaim(t, f.node, "retry on original", caps)
	if second == nil || second.Run.Generation != first.Run.Generation+1 || second.Run.NodeID != first.Run.NodeID {
		t.Fatal("retry switched node")
	}
	// Stable role distinction, even if a candidate subsequently requests review.
	ready := second.Task
	ready.State = "awaiting_integration"
	if !reviewEligible(ready, domain.Node{ID: other.NodeID}) || reviewEligible(ready, domain.Node{ID: f.node.NodeID}) {
		t.Fatal("review routing conflated development")
	}
}

func TestTaskLifecycleWindowsPreflightExplicitHoldAndResume(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	other := f.recoveryNode(t, "Node", 2)
	if e := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if e := tx.Get("node", f.node.NodeID, &n); e != nil {
			return e
		}
		n.Platform = "windows/amd64"
		return tx.Put("node", n.ID, n)
	}); e != nil {
		t.Fatal(e)
	}
	raw, e := f.s.BindTaskRouting(ctx, f.owner, "direct", f.task.ID, domain.TaskRoutingRequest{ExpectedVersion: f.task.Version, DevelopmentNodeID: f.node.NodeID, ReviewNodeID: other.NodeID, Reason: "assigned Windows"})
	_ = decodeTest[domain.Task](t, raw, e)
	caps := recoveryCapabilities("codex")
	base := strings.Repeat("a", 40)
	claim := func(actor Actor, key string, req domain.ClaimRequest) *domain.Assignment {
		t.Helper()
		if e := f.s.ReportNodePresence(ctx, actor, req); e != nil {
			t.Fatal(e)
		}
		b, e := f.s.Claim(ctx, actor, key, req, base)
		return decodeTest[*domain.Assignment](t, b, e)
	}
	if claim(f.node, "legacy", domain.ClaimRequest{Capabilities: caps}) != nil {
		t.Fatal("missing probe got grant")
	}
	for _, q := range f.snapshot(t).Tasks {
		if q.ID == f.task.ID && q.HoldReason != "" {
			t.Fatal("missing evidence was treated as actual failed preflight")
		}
	}
	reviewOnly := domain.ClaimRequest{Capabilities: caps, ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "review", Code: "ready", Ready: true}}}
	if claim(f.node, "review only", reviewOnly) != nil {
		t.Fatal("review probe granted implementation")
	}
	bad := domain.ClaimRequest{Capabilities: caps, ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Code: "windows_command_denied"}}}
	if claim(f.node, "failed probe", bad) != nil {
		t.Fatal("failed probe created Run")
	}
	snap := f.snapshot(t)
	task := snap.Tasks[0]
	if task.HoldReason != "execution_preflight_failed" || len(snap.Runs) != 0 {
		t.Fatalf("missing known failure hold %+v", task)
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "before reprobe", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e == nil {
		t.Fatal("owner bypassed failed probe")
	}
	good := domain.ClaimRequest{Capabilities: caps, ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Code: "ready", Ready: true}}}
	if claim(f.node, "ready before owner", good) != nil {
		t.Fatal("positive probe silently resumed")
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "after owner", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e != nil {
		t.Fatal(e)
	}
	if claim(other, "wrong host", domain.ClaimRequest{Capabilities: caps}) != nil {
		t.Fatal("other host substituted")
	}
	got := claim(f.node, "first actual run", good)
	if got == nil || got.Run.Generation != 1 || got.Run.NodeID != task.DevelopmentNodeID {
		t.Fatal("unexpected run")
	}
	if _, e = f.s.Complete(ctx, f.node, "workspace command denied", got.Run.ID, domain.CompleteRequest{Generation: 1, Status: domain.CompletionTerminalFailure, ExecutionFailureCode: "windows_command_denied", Quiescent: true}); e != nil {
		t.Fatal(e)
	}
	snap = f.snapshot(t)
	task = snap.Tasks[0]
	if task.HoldReason != "human_decision" || snap.Runs[0].FailureKind != "windows_command_denied" || len(snap.Runs) != 1 {
		t.Fatal("terminal failure lost receipt")
	}
	// A presence or a claim can already be in flight with the previous success.
	if e = f.s.ReportNodePresence(ctx, f.node, good); e != nil {
		t.Fatal(e)
	}
	if claim(f.node, "cached ready", good) != nil {
		t.Fatal("cached check repeated a failed launch")
	}
	resume := func(key string) error {
		_, err := f.s.TaskAction(ctx, f.owner, key, task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version})
		return err
	}
	if resume("cached resume") == nil {
		t.Fatal("resumed with a pre-failure positive")
	}
	if e = f.s.ReportNodePresence(ctx, f.node, reviewOnly); e != nil || resume("pending resume") == nil {
		t.Fatal("pending probe cleared failure")
	}
	if e = f.s.ReportNodePresence(ctx, f.node, good); e != nil || resume("new probe resume") != nil {
		t.Fatal("fresh check did not enable Owner recovery")
	}
	if next := claim(f.node, "resumed", good); next == nil || next.Run.Generation != 2 || next.Run.NodeID != f.node.NodeID {
		t.Fatal("fresh check and Owner resume did not keep the original host")
	}
}

func scopePlannedITFixture(t *testing.T) (*itFixture, *PlanningWorker) {
	t.Helper()
	ctx := context.Background()
	f := newITFixture(t)
	raw, e := f.s.CreateRequirement(ctx, f.owner, "r", domain.Requirement{Title: "Source", Body: "Implement source"})
	req := decodeTest[domain.Requirement](t, raw, e)
	raw, e = f.s.SavePlanning(ctx, f.owner, "goal", domain.PlanningSaveRequest{Document: domain.PlanningDocument{Objective: "Build", NonGoals: "No publication changes", Acceptance: "Tests pass", RequirementIDs: []string{req.ID}, Architecture: "Go modules", DirectoryOutline: "src/", AllowedRoots: []string{"src"}, BudgetSeconds: 10000}})
	goal := decodeTest[domain.PlanningDocument](t, raw, e)
	raw, e = f.s.AuthorizePlanning(ctx, f.owner, "goal approve", domain.VersionRequest{ExpectedVersion: goal.Version})
	goal = decodeTest[domain.PlanningDocument](t, raw, e)
	settings := f.snapshot(t).Automation
	settings.Enabled = true
	if _, e = f.s.ConfigureAutomation(ctx, f.owner, "automation", domain.AutomationRequest{ExpectedVersion: settings.Version, Settings: settings}); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ConfigureTaskApprovalAutomation(ctx, f.owner, "delegate-task-approval", domain.TaskApprovalAutomationRequest{ExpectedVersion: settings.Version + 1, Enabled: &settings.Enabled}); e != nil {
		t.Fatal(e)
	}
	raw, e = f.s.SchedulePlanning(ctx, f.owner, "plan", domain.PlanningMessageRequest{ExpectedVersion: goal.Version, Text: "Plan scoped change"})
	_ = decodeTest[domain.PlanningRun](t, raw, e)
	plan := domain.LeaderResult{Reply: "Ready", Ready: true, MissingItems: []string{}, Clarifications: []string{}, Scopes: []domain.ScopeProposal{}, MajorDecisions: []domain.MajorDecisionProposal{}, Tasks: []domain.TaskProposal{{Key: "new", Title: "Implementation", Objective: "Edit", Acceptance: "Check", RequirementIDs: []string{req.ID}, Paths: []string{"src/base.txt"}, Dependencies: []string{}, HotResources: []string{}, BudgetSeconds: 100, MaxRunSeconds: 30, MaxRepairs: 1, MaxRetries: 2}}}
	worker := &PlanningWorker{Service: f.s, Executor: resultExecutor(plan)}
	if e = worker.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	return f, worker
}

func TestScopeFixedTreeDeniedThenSupplementAndSameNodeContinuation(t *testing.T) {
	ctx := context.Background()
	f, worker := scopePlannedITFixture(t)
	a := f.claim(t, "implement")
	if a.Run.Base != string(f.b) {
		t.Fatal("fixture base not fixed")
	}
	raw, e := f.s.RequestScope(ctx, f.node, "scope", a.Run.ID, domain.RunScopeRequest{Generation: a.Run.Generation, Reason: "Need helper", Paths: []string{"src/helper.txt"}})
	request := decodeTest[domain.ScopeAssessment](t, raw, e)
	preservation := &domain.ScopePreservationReceipt{RunID: a.Run.ID, Generation: a.Run.Generation, Base: a.Run.Base, State: "preserved", ManifestSHA256: strings.Repeat("b", 64), Changes: []domain.ScopePreservedChange{{Path: "src/base.txt", Status: "modified", SHA256: strings.Repeat("c", 64), Size: 1}}}
	if _, e = f.s.Complete(ctx, f.node, "stopped", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "stopped", Quiescent: true, ElapsedSeconds: 1, ScopePreservation: preservation}); e != nil {
		t.Fatal(e)
	}
	snap := f.snapshot(t)
	var task domain.Task
	for _, q := range snap.Tasks {
		if q.ID == a.Task.ID {
			task = q
		}
	}
	worker.Executor = resultExecutor(scopeResult(task, request))
	if e = worker.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	request = f.snapshot(t).ScopeRequests[0]
	if request.State != "awaiting_owner" {
		t.Fatal("missing actual proposal")
	}
	// The real Git tree preview confirms both an existing path and a future literal.
	preview, e := f.w.PreviewTaskScope(ctx, f.owner, domain.TaskScopePreviewRequest{TaskID: task.ID, ExpectedVersion: task.Version, AllowedPaths: request.ProposedPaths})
	if e != nil || !preview.Complete || preview.BaseCommit != a.Run.Base || len(preview.BlockedPaths) != 0 {
		t.Fatalf("real fixed preview %+v %v", preview, e)
	}
	raw, e = f.w.ResolveScopeRequest(ctx, f.owner, "denied", request.ID, domain.ScopeResolutionRequest{ExpectedVersion: request.Version, ExpectedTaskVersion: task.Version, Action: "deny", Reason: "Wait for owner review"})
	request = decodeTest[domain.ScopeAssessment](t, raw, e)
	if request.State != "denied" {
		t.Fatal("scope not denied")
	}
	snap = f.snapshot(t)
	for _, q := range snap.Tasks {
		if q.ID == a.Task.ID {
			task = q
		}
	}
	if containsPaths(task.AllowedPaths, []string{"src/helper.txt"}) || task.ScopeContinuation == nil {
		t.Fatal("denial changed scope or lost original receipt")
	}
	raw, e = f.w.ResolveScopeRequest(ctx, f.owner, "supplement", request.ID, domain.ScopeResolutionRequest{ExpectedVersion: request.Version, ExpectedTaskVersion: task.Version, Action: "approve", Reason: "Owner now confirmed helper"})
	request = decodeTest[domain.ScopeAssessment](t, raw, e)
	if request.State != "consumed" {
		t.Fatal("supplement not consumed")
	}
	snap = f.snapshot(t)
	for _, q := range snap.Tasks {
		if q.ID == a.Task.ID {
			task = q
		}
	}
	if task.ScopeContinuation == nil || task.ScopeContinuation.NodeID != f.node.NodeID || task.ScopeContinuation.Base != a.Run.Base || task.ScopeContinuation.AuthorizationVersion != task.AuthorizationVersion || task.ScopeContinuation.Preservation.ManifestSHA256 != preservation.ManifestSHA256 {
		t.Fatalf("continuation proof absent %+v", task.ScopeContinuation)
	}
	// An old client cannot ignore the continuation contract and start from zero.
	claim := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), AssignmentContextVersion: domain.AssignmentContextVersion}
	raw, e = f.w.Claim(ctx, f.node, "old runner", claim)
	if got := decodeTest[*domain.Assignment](t, raw, e); got != nil {
		t.Fatal("legacy client received continuation without support")
	}
	claim.ScopeContinuationVersion = 1
	raw, e = f.w.Claim(ctx, f.node, "new fenced continuation", claim)
	next := decodeTest[*domain.Assignment](t, raw, e)
	if next == nil || next.ScopeContinuation == nil || next.Run.Generation != a.Run.Generation+1 || next.Run.NodeID != a.Run.NodeID || next.Run.Base != a.Run.Base || next.ScopeContinuation.ManifestSHA256 != preservation.ManifestSHA256 {
		t.Fatalf("unbound continuation %+v", next)
	}
}

func TestRepairScopeContinuationKeepsRejectedCandidateAndFencesMainDrift(t *testing.T) {
	for _, drift := range []bool{false, true} {
		name := "fixed"
		if drift {
			name = "drift"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f, worker := scopePlannedITFixture(t)
			_ = f.implement(t, "src/base.txt")
			prior := f.candidate(t)
			review := f.claim(t, "review")
			if _, e := f.s.Complete(ctx, f.node, "review rejection", review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, Review: testReview(review, domain.Review{Candidate: prior.Commit, Verdict: "changes_requested", Summary: "Fix implementation", Findings: []string{"Fix defect"}})}); e != nil {
				t.Fatal(e)
			}
			repair := f.claim(t, "implement")
			if repair.Run.Base != prior.Commit || repair.Run.CandidateID != prior.ID {
				t.Fatal("repair did not use fixed candidate")
			}
			raw, e := f.s.RequestScope(ctx, f.node, "repair scope", repair.Run.ID, domain.RunScopeRequest{Generation: repair.Run.Generation, Reason: "Need helper while repairing", Paths: []string{"src/helper.txt"}})
			request := decodeTest[domain.ScopeAssessment](t, raw, e)
			preservation := fixtureScopeReceipt(repair.Run)
			if _, e = f.s.Complete(ctx, f.node, "repair stop", repair.Run.ID, domain.CompleteRequest{Generation: repair.Run.Generation, Status: "stopped", Quiescent: true, ElapsedSeconds: 1, ScopePreservation: preservation}); e != nil {
				t.Fatal(e)
			}
			var task domain.Task
			for _, q := range f.snapshot(t).Tasks {
				if q.ID == repair.Task.ID {
					task = q
				}
			}
			worker.Executor = resultExecutor(scopeResult(task, request))
			if e = worker.Tick(ctx); e != nil {
				t.Fatal(e)
			}
			request = f.snapshot(t).ScopeRequests[0]
			if request.State != "awaiting_owner" {
				t.Fatal("repair scope proposal absent")
			}
			preview, e := f.w.PreviewTaskScope(ctx, f.owner, domain.TaskScopePreviewRequest{TaskID: task.ID, ExpectedVersion: task.Version, AllowedPaths: request.ProposedPaths})
			if e != nil || !preview.Complete || preview.BaseCommit != prior.Commit {
				t.Fatalf("repair fixed candidate preview failed %+v %v", preview, e)
			}
			raw, e = f.w.ResolveScopeRequest(ctx, f.owner, "approve repair scope", request.ID, domain.ScopeResolutionRequest{ExpectedVersion: request.Version, ExpectedTaskVersion: task.Version, Action: "approve", Reason: "Owner verified repair scope"})
			request = decodeTest[domain.ScopeAssessment](t, raw, e)
			if request.State != "consumed" {
				t.Fatal("repair scope not approved")
			}
			if drift {
				dir := filepath.Join(t.TempDir(), "main")
				if e = f.g.Clone(ctx, f.remote, dir); e != nil {
					t.Fatal(e)
				}
				if e = f.g.Checkout(ctx, dir, f.b); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(filepath.Join(dir, "src", "other.txt"), []byte("new main"), 0600); e != nil {
					t.Fatal(e)
				}
				commit, e := f.g.CommitAll(ctx, dir, "move main", gitops.Identity{})
				if e != nil {
					t.Fatal(e)
				}
				binary, e := exec.LookPath("git")
				if e != nil {
					t.Fatal(e)
				}
				itGit(t, binary, dir, "push", "--", f.remote, string(commit)+":refs/heads/main")
			}
			req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), AssignmentContextVersion: domain.AssignmentContextVersion, ScopeContinuationVersion: 1}
			raw, e = f.w.Claim(ctx, f.node, "continue repair", req)
			next := decodeTest[*domain.Assignment](t, raw, e)
			if drift {
				if next != nil {
					t.Fatal("old repair replayed across changed main")
				}
				for _, q := range f.snapshot(t).Tasks {
					if q.ID == repair.Task.ID && q.HoldReason != "human_decision" {
						t.Fatal("main drift not visible")
					}
				}
			} else if next == nil || next.Run.Base != prior.Commit || next.Run.CandidateID != prior.ID || next.ScopeContinuation == nil || next.Run.NodeID != repair.Run.NodeID || next.Run.Generation != repair.Run.Generation+1 {
				t.Fatalf("scope continuation lost fixed repair candidate %+v", next)
			}
			if f.candidate(t).State != "rejected" {
				t.Fatal("scope approval revived old candidate")
			}
		})
	}
}

// A newly recovered node can take a previously Owner-approved task without
// another approval, only if automation is enabled and nothing ever ran.
func TestAutomaticWindowsPreclaimRecoveryOriginalNode(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	other := f.recoveryNode(t, "Other", 2)
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if e := tx.Get("node", f.node.NodeID, &n); e != nil {
			return e
		}
		n.Platform = "windows/amd64"
		if e := tx.Put("node", n.ID, n); e != nil {
			return e
		}
		settings, e := automation(tx)
		if e != nil {
			return e
		}
		settings.Enabled = true
		return tx.Put("automation", "current", settings)
	}); err != nil {
		t.Fatal(err)
	}
	raw, e := f.s.BindTaskRouting(ctx, f.owner, "recover route", f.task.ID, domain.TaskRoutingRequest{ExpectedVersion: f.task.Version, DevelopmentNodeID: f.node.NodeID, ReviewNodeID: other.NodeID, Reason: "original host"})
	original := decodeTest[domain.Task](t, raw, e)
	caps := recoveryCapabilities("codex")
	base := strings.Repeat("a", 40)
	claim := func(actor Actor, key string, ready bool, role string) *domain.Assignment {
		t.Helper()
		code := "windows_execution_unready"
		if ready {
			code = "ready"
		}
		req := domain.ClaimRequest{Capabilities: caps, ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: role, Code: code, Ready: ready}}}
		if err := f.s.ReportNodePresence(ctx, actor, req); err != nil {
			t.Fatal(err)
		}
		b, e := f.s.Claim(ctx, actor, key, req, base)
		return decodeTest[*domain.Assignment](t, b, e)
	}
	if claim(f.node, "bad", false, "implement") != nil {
		t.Fatal("failed probe obtained Run")
	}
	held := f.snapshot(t).Tasks[0]
	if held.HoldReason != "execution_preflight_failed" || len(f.snapshot(t).Runs) != 0 {
		t.Fatal("not a preclaim-only hold")
	}
	if claim(f.node, "review", true, "review") != nil {
		t.Fatal("wrong role got Run")
	}
	if claim(other, "wrong host", true, "implement") != nil {
		t.Fatal("wrong host got Run")
	}
	got := claim(f.node, "recovered", true, "implement")
	if got == nil || got.Run.NodeID != f.node.NodeID || got.Run.Generation != 1 || got.Task.AuthorizationVersion != original.AuthorizationVersion || got.Task.ApprovedVersion != original.ApprovedVersion || got.Task.Retries != 0 || got.Task.Repairs != 0 {
		t.Fatalf("unexpected recovery: %+v", got)
	}
	replay := claim(f.node, "recovered", true, "implement")
	if replay == nil || replay.Run.ID != got.Run.ID || len(f.snapshot(t).Runs) != 1 {
		t.Fatal("repeated claim changed execution")
	}
}

func TestAutomaticWindowsPreclaimRecoveryNeverOverridesOtherHolds(t *testing.T) {
	settings := domain.AutomationSettings{Enabled: true}
	task := domain.Task{ID: "task", State: "ready", HoldReason: "execution_preflight_failed", ApprovedVersion: 2, DevelopmentNodeID: "original", Tool: "codex"}
	node := domain.Node{ID: "original", Platform: "windows/amd64", ExecutionPreflightVersion: 1, ExecutionPreflights: []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "implement", Ready: true, Code: "ready"}}}
	if !automaticPreclaimRecovery(settings, task, node, nil) {
		t.Fatal("eligible first claim not recognized")
	}
	for _, tc := range []struct {
		name   string
		change func(*domain.Task, *domain.Node, *domain.AutomationSettings)
	}{
		{"manual pause", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) { t.HoldReason = "paused" }},
		{"human decision", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) { t.HoldReason = "human_decision" }},
		{"prior generation", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) { t.Generation = 1 }},
		{"fixed candidate", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) { t.CurrentCandidateID = "fixed" }},
		{"delivery outcome", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) {
			t.DeliveryOutcome = &domain.DeliveryOutcomeStatus{}
		}},
		{"scope continuation", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) {
			t.ScopeContinuation = &domain.ScopeContinuation{}
		}},
		{"changed node", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) { t.DevelopmentNodeID = "other" }},
		{"review only", func(_ *domain.Task, n *domain.Node, _ *domain.AutomationSettings) {
			n.ExecutionPreflights = []domain.ExecutionPreflightReceipt{{Tool: "codex", Role: "review", Code: "ready", Ready: true}}
		}},
		{"revoked", func(_ *domain.Task, n *domain.Node, _ *domain.AutomationSettings) { n.Revoked = true }},
		{"disabled", func(_ *domain.Task, _ *domain.Node, s *domain.AutomationSettings) { s.Enabled = false }},
		{"no Owner approval", func(t *domain.Task, _ *domain.Node, _ *domain.AutomationSettings) {
			t.LeaderApproval = &domain.LeaderTaskApproval{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b, c := task, node, settings
			tc.change(&a, &b, &c)
			if automaticPreclaimRecovery(c, a, b, nil) {
				t.Fatal("unsafe automatic resume")
			}
		})
	}
	if automaticPreclaimRecovery(settings, task, node, []domain.Run{{TaskID: task.ID, State: "lost"}}) {
		t.Fatal("historical uncertain Run ignored")
	}
}
