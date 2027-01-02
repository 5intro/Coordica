package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func continuousFixture(t *testing.T) (*serviceFixture, domain.ContinuousPlanningAuthorization) {
	return continuousFixtureRequirements(t, 1)
}
func continuousFixtureRequirements(t *testing.T, count int) (*serviceFixture, domain.ContinuousPlanningAuthorization) {
	t.Helper()
	ctx := context.Background()
	f, d, result := planningFixture(t, true)
	if count > 1 {
		for i := 1; i < count; i++ {
			raw, err := f.s.CreateRequirement(ctx, f.owner, "additional-req-"+string(rune('0'+i)), domain.Requirement{Title: "Additional stage", Body: "Separate independent requirement"})
			req := decodeTest[domain.Requirement](t, raw, err)
			d.RequirementIDs = append(d.RequirementIDs, req.ID)
		}
		raw, err := f.s.SavePlanning(ctx, f.owner, "goal-with-stages", domain.PlanningSaveRequest{ExpectedVersion: d.Version, Document: d})
		d = decodeTest[domain.PlanningDocument](t, raw, err)
		raw, err = f.s.AuthorizePlanning(ctx, f.owner, "authorize-stages", domain.VersionRequest{ExpectedVersion: d.Version})
		d = decodeTest[domain.PlanningDocument](t, raw, err)
	}
	result.Tasks = []domain.TaskProposal{}
	scheduleTest(t, f, d, "initial-goal")
	if err := (&PlanningWorker{Service: f.s, Executor: resultExecutor(result)}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReportNodePresence(ctx, f.node, domain.ClaimRequest{Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "continuous-share", domain.WorkShareCreateRequest{Title: "原主机职责", NodeID: f.node.NodeID})
	sh := decodeTest[domain.WorkShare](t, raw, err)
	var facts domain.ContinuousPlanningAuthorization
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var e error
		facts, e = continuousPlanningFacts(tx, sh.ID, d.RequirementIDs, []string{"src/**"}, nil)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	enabled := true
	in := domain.ContinuousPlanningAuthorizationRequest{Enabled: &enabled, ExpectedWorkShareVersion: facts.WorkShareVersion, ExpectedNodeID: facts.NodeID, ExpectedGoalVersion: facts.GoalVersion, ExpectedGoalAuthorizationVersion: facts.GoalAuthorizationVersion, ExpectedBaselineVersion: facts.BaselineVersion, ExpectedBaselineDigest: facts.BaselineDigest, ExpectedPolicyVersion: facts.PolicyVersion, ExpectedTestPolicyVersion: facts.TestPolicyVersion, RequirementIDs: facts.RequirementIDs, ExpectedRequirementRevisions: facts.RequirementRevisions, AllowedPaths: facts.AllowedPaths, Rules: "CONFIRMED_RULE: only independent remaining source task", Reason: "Owner confirmed synthetic grant"}
	raw, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "authorize-continuous", sh.ID, in)
	g := decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	return f, g
}
func fixtureContinuousStatus(t *testing.T, f *serviceFixture, g domain.ContinuousPlanningAuthorization) domain.ContinuousPlanningStatus {
	t.Helper()
	var v domain.ContinuousPlanningStatus
	if err := f.s.DB.View(context.Background(), func(tx *store.Tx) error { var e error; v, e = continuousPlanningStatus(tx, f.s, g); return e }); err != nil {
		t.Fatal(err)
	}
	return v
}
func continuousResult(g domain.ContinuousPlanningAuthorization) domain.LeaderResult {
	key := "continuous_" + strings.TrimPrefix(continuousPlanningRunID(g.WorkShareID, g.Version, g.RequirementIDs[0]), "plan_cont_")
	return domain.LeaderResult{Reply: "One independent stage", Ready: true, MissingItems: []string{}, Clarifications: []string{}, Scopes: []domain.ScopeProposal{}, MajorDecisions: []domain.MajorDecisionProposal{}, Tasks: []domain.TaskProposal{{Key: key, WorkShareID: g.WorkShareID, Title: "Remaining stage", Objective: "Implement unique remaining requirement", Acceptance: "Evidence for the remaining requirement", RequirementIDs: g.RequirementIDs, Paths: []string{"src/widget.go"}, Dependencies: []string{}, HotResources: []string{}, BudgetSeconds: 100, MaxRunSeconds: 20, MaxRepairs: 1, MaxRetries: 1}}}
}
func continuousRuns(t *testing.T, f *serviceFixture) []domain.PlanningRun {
	t.Helper()
	var result []domain.PlanningRun
	for _, r := range f.snapshot(t).PlanningRuns {
		if r.Purpose == continuousPlanningPurpose {
			result = append(result, r)
		}
	}
	return result
}

func TestContinuousPlanningDurableOnceAndDraftOnly(t *testing.T) {
	for _, hosts := range []int{1, 2, 4} {
		t.Run(string(rune('0'+hosts)), func(t *testing.T) {
			ctx := context.Background()
			f, g := continuousFixture(t)
			setLeaderTaskApproval(t, f, "manual-continuous", false)
			var others []Actor
			for i := 1; i < hosts; i++ {
				others = append(others, f.recoveryNode(t, "extra-host-"+string(rune('0'+i)), 1))
			}
			if got := fixtureContinuousStatus(t, f, g); got.Status != "ready" {
				t.Fatal(got)
			}
			w := &PlanningWorker{Service: f.s}
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := w.queueContinuousPlanning(ctx); err != nil {
						t.Error(err)
					}
				}()
			}
			wg.Wait()
			if rs := continuousRuns(t, f); len(rs) != 1 || rs[0].State != "queued" {
				t.Fatal(rs)
			}
			// New service using the same persisted DB: no event re-created.
			db, err := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			f.s = New(db, f.s.Dir)
			f.s.Now = func() time.Time { return f.now }
			w.Service = f.s
			calls := 0
			w.Executor = planningExecFunc(func(_ context.Context, _ string, prompt string) (PlanningOutcome, error) {
				calls++
				for _, text := range []string{"continuous_planning_authorization", "CONFIRMED_RULE", "continuous_planning_event", g.NodeID, g.RequirementIDs[0], g.WorkShareID, "NOT accepted rules"} {
					if !strings.Contains(prompt, text) {
						t.Fatalf("missing exact binding/rule: %s", text)
					}
				}
				b, _ := json.Marshal(continuousResult(g))
				return PlanningOutcome{Output: string(b), TreeStopped: true, ElapsedSeconds: 1}, nil
			})
			if err = w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			rs := continuousRuns(t, f)
			if calls != 1 || len(rs) != 1 || rs[0].State != "succeeded" || len(rs[0].TaskIDs) != 1 {
				t.Fatal(calls, rs)
			}
			var task domain.Task
			if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("task", rs[0].TaskIDs[0], &task) }); err != nil {
				t.Fatal(err)
			}
			if task.State != "draft" || task.ApprovedVersion != 0 || task.WorkShareID != g.WorkShareID || task.DevelopmentNodeID != g.NodeID || task.CurrentRunID != "" {
				t.Fatal(task)
			}
			if got := fixtureContinuousStatus(t, f, g); got.Status != "awaiting_approval" {
				t.Fatal(got)
			}
			if err = w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || len(continuousRuns(t, f)) != 1 {
				t.Fatal("duplicate event")
			}
			raw, err := f.s.TaskAction(ctx, f.owner, "approve-stage", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version})
			approved := decodeTest[domain.Task](t, raw, err)
			if approved.State != "ready" {
				t.Fatal(approved)
			}
			for _, other := range others {
				if claim := f.recoveryClaim(t, other, "wrong-host", recoveryCapabilities("codex")); claim != nil {
					t.Fatal("other host grabbed original work", claim)
				}
			}
			if next := f.claim(t, "original-host"); next == nil || next.Task.ID != task.ID || next.Run.NodeID != g.NodeID {
				t.Fatal(next)
			}
		})
	}
}

func TestContinuousPlanningWaitReasonsAndFences(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*store.Tx, *serviceFixture, domain.ContinuousPlanningAuthorization) error
	}{
		{"offline", "offline", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			var n domain.Node
			if e := tx.Get("node", g.NodeID, &n); e != nil {
				return e
			}
			n.LastSeen = f.now.Add(-time.Minute)
			return tx.Put("node", n.ID, n)
		}},
		{"paused", "paused", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			p, e := getProject(tx)
			if e != nil {
				return e
			}
			p.Paused = true
			return tx.Put("project", p.ID, p)
		}},
		{"revoked", "planning_authorization_revoked", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			g.Enabled = false
			g.Version++
			return tx.Put(continuousPlanningAuthorizationKind, g.WorkShareID, g)
		}},
		{"goal_changed", "no_goal", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			d, e := goalDocument(tx)
			if e != nil {
				return e
			}
			d.Version++
			return tx.Put("planning_document", "current", d)
		}},
		{"baseline_changed", "planning_baseline_changed", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			p, e := initialization(tx)
			if e != nil {
				return e
			}
			p.ApprovedVersion++
			return tx.Put("initialization", "current", p)
		}},
		{"covered", "already_covered", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			return tx.Put("task", "existing-cover", domain.Task{ID: "existing-cover", RequirementIDs: g.RequirementIDs, State: "integrated"})
		}},
		{"completed", "completed", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			task := continuousFixtureTask(g, "completed-cover", g.RequirementIDs)
			return seedContinuousLanded(tx, f, task)
		}},
		{"overlapping-other-share", "scope_conflict", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			if err := tx.Put("work_share", "other-share", domain.WorkShare{ID: "other-share", Version: 1, Title: "Other"}); err != nil {
				return err
			}
			return tx.Put("task", "other-scope", domain.Task{ID: "other-scope", WorkShareID: "other-share", AllowedPaths: []string{"SRC/widget.go"}, RequirementIDs: []string{"different-req"}, State: "draft"})
		}},
		{"repair", "repair_or_evidence", func(tx *store.Tx, f *serviceFixture, g domain.ContinuousPlanningAuthorization) error {
			return tx.Put("task", "existing-repair", domain.Task{ID: "existing-repair", WorkShareID: g.WorkShareID, RequirementIDs: []string{}, State: "awaiting_integration", CurrentCandidateID: "fixed", HoldReason: "human_decision"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, g := continuousFixture(t)
			ctx := context.Background()
			if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tc.change(tx, f, g) }); err != nil {
				t.Fatal(err)
			}
			got := fixtureContinuousStatus(t, f, g)
			if got.Status != tc.want {
				t.Fatalf("got %+v want %s", got, tc.want)
			}
			w := &PlanningWorker{Service: f.s, Executor: planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
				t.Error("unsafe model call")
				return PlanningOutcome{}, errors.New("unexpected")
			})}
			if err := w.queueContinuousPlanning(ctx); err != nil {
				t.Fatal(err)
			}
			if len(continuousRuns(t, f)) != 0 {
				t.Fatal("unsafe new event")
			}
		})
	}
}

func TestContinuousPlanningRejectsInvalidOrStaleOutputWithoutRetry(t *testing.T) {
	for _, kind := range []string{"wrong_share", "widen", "duplicate", "scope_collision", "revoked", "empty"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			f, g := continuousFixture(t)
			calls := 0
			w := &PlanningWorker{Service: f.s, Executor: planningExecFunc(func(_ context.Context, _ string, _ string) (PlanningOutcome, error) {
				calls++
				res := continuousResult(g)
				switch kind {
				case "wrong_share":
					res.Tasks[0].WorkShareID = "foreign"
				case "widen":
					res.Tasks[0].Paths = []string{"docs/**"}
				case "duplicate":
					if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
						return tx.Put("task", "competing", domain.Task{ID: "competing", RequirementIDs: g.RequirementIDs, State: "draft"})
					}); err != nil {
						t.Fatal(err)
					}
				case "scope_collision":
					if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
						if err := tx.Put("work_share", "other-share", domain.WorkShare{ID: "other-share", Version: 1, Title: "Other"}); err != nil {
							return err
						}
						return tx.Put("task", "later-conflicting", domain.Task{ID: "later-conflicting", WorkShareID: "other-share", AllowedPaths: []string{"src/widget.go"}, RequirementIDs: []string{"different-req"}, State: "draft"})
					}); err != nil {
						t.Fatal(err)
					}
				case "revoked":
					disabled := false
					if _, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "revoke-running", g.WorkShareID, domain.ContinuousPlanningAuthorizationRequest{Enabled: &disabled, ExpectedVersion: g.Version, Reason: "Stop before application"}); err != nil {
						t.Fatal(err)
					}
				case "empty":
					res.Tasks = []domain.TaskProposal{}
				}
				raw, _ := json.Marshal(res)
				return PlanningOutcome{Output: string(raw), TreeStopped: true, ElapsedSeconds: 1}, nil
			})}
			if err := w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			rs := continuousRuns(t, f)
			if calls != 1 || len(rs) != 1 || len(rs[0].TaskIDs) != 0 {
				t.Fatal(calls, rs)
			}
			if err := w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || len(continuousRuns(t, f)) != 1 {
				t.Fatal("model retried terminal event")
			}
		})
	}
}

func TestContinuousPlanningPredecessorCompletionRetainsEdge(t *testing.T) {
	f, g := continuousFixtureRequirements(t, 2)
	ctx := context.Background()
	predecessor := continuousFixtureTask(g, "predecessor", []string{g.RequirementIDs[0]})
	predecessor.State = "ready"
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("task", predecessor.ID, predecessor) }); err != nil {
		t.Fatal(err)
	}
	var facts domain.ContinuousPlanningAuthorization
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		facts, err = continuousPlanningFacts(tx, g.WorkShareID, g.RequirementIDs, g.AllowedPaths, []string{predecessor.ID})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	enabled := true
	in := domain.ContinuousPlanningAuthorizationRequest{ExpectedVersion: g.Version, Enabled: &enabled, ExpectedWorkShareVersion: facts.WorkShareVersion, ExpectedNodeID: facts.NodeID, ExpectedGoalVersion: facts.GoalVersion, ExpectedGoalAuthorizationVersion: facts.GoalAuthorizationVersion, ExpectedBaselineVersion: facts.BaselineVersion, ExpectedBaselineDigest: facts.BaselineDigest, ExpectedPolicyVersion: facts.PolicyVersion, ExpectedTestPolicyVersion: facts.TestPolicyVersion, RequirementIDs: facts.RequirementIDs, ExpectedRequirementRevisions: facts.RequirementRevisions, AllowedPaths: facts.AllowedPaths, PredecessorTaskIDs: facts.PredecessorTaskIDs, ExpectedPredecessorAuthorizationVersions: facts.PredecessorAuthorizationVersions, Rules: g.Rules, Reason: "Owner confirms predecessor"}
	raw, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "add-dependency", g.WorkShareID, in)
	g = decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	if v := fixtureContinuousStatus(t, f, g); v.Status != "dependencies" {
		t.Fatal(v)
	}
	w := &PlanningWorker{Service: f.s}
	if err = w.queueContinuousPlanning(ctx); err != nil {
		t.Fatal(err)
	}
	if len(continuousRuns(t, f)) != 0 {
		t.Fatal("dependency bypass")
	}
	predecessor.Version++
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return seedContinuousLanded(tx, f, predecessor) }); err != nil {
		t.Fatal(err)
	}
	v := fixtureContinuousStatus(t, f, g)
	if v.Status != "ready" || len(v.RemainingRequirementIDs) != 1 {
		t.Fatal(v)
	}
	single := g
	single.RequirementIDs = v.RemainingRequirementIDs
	w.Executor = resultExecutor(continuousResult(single))
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	runs := continuousRuns(t, f)
	if len(runs) != 1 || len(runs[0].TaskIDs) != 1 {
		t.Fatal(runs)
	}
	var task domain.Task
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("task", runs[0].TaskIDs[0], &task) }); err != nil {
		t.Fatal(err)
	}
	if len(task.Dependencies) != 1 || task.Dependencies[0] != predecessor.ID || task.State != "ready" || task.ApprovedVersion != task.Version || task.LeaderApproval == nil || task.DevelopmentNodeID != g.NodeID {
		t.Fatal(task)
	}
}

func TestContinuousPlanningScopeDoesNotBroadenExactFiles(t *testing.T) {
	for _, tc := range []struct {
		p, a    []string
		allowed bool
	}{
		{[]string{"src/widget.go"}, []string{"src/**"}, true},
		{[]string{"src/nested/**"}, []string{"src/**"}, true},
		{[]string{"src/widget.go"}, []string{"src/widget.go"}, true},
		{[]string{"src/widget.go/**"}, []string{"src/widget.go"}, false},
		{[]string{"src/widget.go/other"}, []string{"src/widget.go"}, false},
		{[]string{"src/**"}, []string{"src/widget.go"}, false},
		{[]string{"src2/x"}, []string{"src/**"}, false},
	} {
		if got := continuousScopeContained(tc.p, tc.a); got != tc.allowed {
			t.Fatal(tc, got)
		}
	}
}

func TestContinuousPlanningFormalAcceptanceIsNotMergeSuccess(t *testing.T) {
	f, g := continuousFixture(t)
	ctx := context.Background()
	reqID := g.RequirementIDs[0]
	task := continuousFixtureTask(g, "fixed-stage", []string{reqID})
	task.State = "integrated"
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
		if ok, err := continuousStageAccepted(tx, task); err != nil || ok {
			t.Fatalf("state alone treated as acceptance: %t %v", ok, err)
		}
		if err := seedContinuousLanded(tx, f, task); err != nil {
			return err
		}
		if err := tx.Get("task", task.ID, &task); err != nil {
			return err
		}
		var c domain.Candidate
		if err := tx.Get("candidate", task.CurrentCandidateID, &c); err != nil {
			return err
		}
		commit := c.Commit
		if err := tx.Put("acceptance_plan", reqID, domain.AcceptancePlan{RequirementID: reqID, Revision: g.RequirementRevisions[reqID], Version: 1, Criteria: []domain.AcceptanceCriterion{{ID: "manual", Title: "Manual confirmation", Method: "manual"}}}); err != nil {
			return err
		}
		if ok, err := continuousStageAccepted(tx, task); err != nil || ok {
			t.Fatalf("merge alone treated as acceptance: %t %v", ok, err)
		}
		coverage, err := acceptanceCoverage(tx, reqID, commit)
		if err != nil {
			return err
		}
		if _, err = (AcceptanceSignoffs{Service: f.s}).apply(tx, f.owner, domain.AcceptanceSignoffRequest{RequirementID: reqID, Commit: commit, Action: "accept", ExpectedDigest: coverage.Digest, ManualCriteria: []string{"manual"}, Note: "synthetic actual signoff"}, commit); err != nil {
			return err
		}
		if ok, err := continuousStageAccepted(tx, task); err != nil || !ok {
			t.Fatalf("exact acceptance not recognized: %t %v", ok, err)
		}
		var plan domain.AcceptancePlan
		if err = tx.Get("acceptance_plan", reqID, &plan); err != nil {
			return err
		}
		plan.Version++
		if err = tx.Put("acceptance_plan", reqID, plan); err != nil {
			return err
		}
		if ok, err := continuousStageAccepted(tx, task); err != nil || ok {
			t.Fatalf("stale signoff accepted: %t %v", ok, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestContinuousPlanningMultipleStagesRecordPreviousTaskDependency(t *testing.T) {
	f, g := continuousFixtureRequirements(t, 2)
	setLeaderTaskApproval(t, f, "manual-continuous", false)
	ctx := context.Background()
	next := fixtureContinuousStatus(t, f, g)
	if next.Status != "ready" || len(next.RemainingRequirementIDs) != 2 {
		t.Fatal(next)
	}
	one := g
	one.RequirementIDs = []string{next.RemainingRequirementIDs[0]}
	w := &PlanningWorker{Service: f.s, Executor: resultExecutor(continuousResult(one))}
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	runs := continuousRuns(t, f)
	if len(runs) != 1 || len(runs[0].TaskIDs) != 1 {
		t.Fatal(runs)
	}
	var first domain.Task
	if err := f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("task", runs[0].TaskIDs[0], &first) }); err != nil {
		t.Fatal(err)
	}
	// A real Owner approval, then synthetic trusted completed stage state.
	raw, err := f.s.TaskAction(ctx, f.owner, "accept-first-draft", first.ID, "approve", domain.VersionRequest{ExpectedVersion: first.Version})
	first = decodeTest[domain.Task](t, raw, err)
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		first.Version++
		return seedContinuousLanded(tx, f, first)
	}); err != nil {
		t.Fatal(err)
	}
	next = fixtureContinuousStatus(t, f, g)
	if next.Status != "ready" || len(next.RemainingRequirementIDs) != 1 {
		t.Fatal(next)
	}
	two := g
	two.RequirementIDs = next.RemainingRequirementIDs
	result := continuousResult(two)
	w.Executor = resultExecutor(result)
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	runs = continuousRuns(t, f)
	if len(runs) != 2 {
		t.Fatal(runs)
	}
	for _, r := range runs {
		if r.ContinuousPlanning.RequirementID != two.RequirementIDs[0] {
			continue
		}
		if r.State != "succeeded" || len(r.TaskIDs) != 1 || r.ContinuousPlanning.PredecessorAuthorizationVersions[first.ID] != first.AuthorizationVersion {
			t.Fatal(r)
		}
		var second domain.Task
		if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("task", r.TaskIDs[0], &second) }); err != nil {
			t.Fatal(err)
		}
		if !sameStrings(second.Dependencies, []string{first.ID}) || second.DevelopmentNodeID != first.DevelopmentNodeID || second.State != "draft" {
			t.Fatal(second)
		}
	}
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(continuousRuns(t, f)) != 2 {
		t.Fatal("duplicate third event")
	}
}

// Synthetic completed records include the authenticated model/source/validation
// and merge witnesses the real Center persists. No external repository/run.
func continuousFixtureTask(g domain.ContinuousPlanningAuthorization, id string, requirements []string) domain.Task {
	rev := map[string]int64{}
	for _, r := range requirements {
		rev[r] = g.RequirementRevisions[r]
	}
	return domain.Task{ID: id, Version: 1, AuthorizationVersion: 1, ApprovedVersion: 1, GoalVersion: g.GoalVersion, GoalAuthorizationVersion: g.GoalAuthorizationVersion, BaselineVersion: g.BaselineVersion, BaselineDigest: g.BaselineDigest, RequirementIDs: requirements, RequirementRevisions: rev, AllowedPaths: []string{"src/widget.go"}, Tool: "codex", State: "integrated"}
}
func seedContinuousLanded(tx *store.Tx, f *serviceFixture, t domain.Task) error {
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	t.State = "integrated"
	t.Generation = 3
	t.CurrentRunID = ""
	t.HoldReason = ""
	t.CurrentCandidateID = "candidate-" + t.ID
	commit := Hash("commit-" + t.ID)[:40]
	head := Hash("head-" + t.ID)[:40]
	cp := &domain.CheckPlan{PolicyVersion: p.TestPolicyVersion, Digest: Hash("checkplan-" + t.ID), Checks: p.Checks}
	checks := []domain.CheckResult{}
	for _, check := range cp.Checks {
		checks = append(checks, domain.CheckResult{Name: check.Name, Passed: true, ExitCode: 0, Output: "synthetic success"})
	}
	source := domain.Run{ID: "implement-" + t.ID, TaskID: t.ID, Kind: "implement", NodeID: t.DevelopmentNodeID, State: "succeeded", Quiescent: true, FinishedAt: &f.now, Generation: 1, AuthorizationVersion: t.AuthorizationVersion, PolicyVersion: p.PolicyVersion, BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest, GoalVersion: t.GoalVersion, GoalAuthorizationVersion: t.GoalAuthorizationVersion, RequirementRevisions: t.RequirementRevisions, Head: head}
	check := source
	check.ID = "validation-" + t.ID
	check.Kind = "validation"
	check.Generation = 2
	check.Base = commit
	check.CandidateID = t.CurrentCandidateID
	check.CheckPlanDigest = cp.Digest
	check.CheckResults = checks
	reviewRun := source
	reviewRun.ID = "review-" + t.ID
	reviewRun.Kind = "review"
	reviewRun.Generation = 3
	reviewRun.Base = commit
	reviewRun.CandidateID = t.CurrentCandidateID
	review := domain.Review{RunID: reviewRun.ID, Candidate: commit, Verdict: "approve", Summary: "synthetic stopped review", Findings: []string{}}
	candidate := domain.Candidate{ID: t.CurrentCandidateID, TaskID: t.ID, SourceRunID: source.ID, AuthorizationVersion: t.AuthorizationVersion, PolicyVersion: p.PolicyVersion, BaselineVersion: t.BaselineVersion, BaselineDigest: t.BaselineDigest, State: "landed", Head: head, Commit: commit, CheckPlan: cp, CheckRunID: check.ID, Checks: checks, Review: &review}
	intent := domain.Intent{ID: "intent-" + t.ID, CandidateID: candidate.ID, Desired: commit, State: "completed"}
	for _, run := range []domain.Run{source, check, reviewRun} {
		if err = tx.Put("run", run.ID, run); err != nil {
			return err
		}
	}
	if err = tx.Put("candidate", candidate.ID, candidate); err != nil {
		return err
	}
	if err = tx.Put("review_receipt", review.RunID, review); err != nil {
		return err
	}
	if err = tx.Put("intent", intent.ID, intent); err != nil {
		return err
	}
	return tx.Put("task", t.ID, t)
}
