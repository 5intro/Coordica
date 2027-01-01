package app

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func continuousGrantFixture(t *testing.T) (*serviceFixture, domain.WorkShare, domain.ContinuousPlanningAuthorizationRequest) {
	t.Helper()
	ctx := context.Background()
	f, d, result := planningFixture(t, true)
	result.Tasks = []domain.TaskProposal{}
	scheduleTest(t, f, d, "cp-admit")
	if err := (&PlanningWorker{Service: f.s, Executor: resultExecutor(result)}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	shRaw, err := f.s.CreateWorkShare(ctx, f.owner, "cp-share", domain.WorkShareCreateRequest{Title: "原份额", NodeID: f.node.NodeID})
	sh := decodeTest[domain.WorkShare](t, shRaw, err)
	req := continuousObservedRequest(t, f, sh, d.RequirementIDs, nil)
	return f, sh, req
}

func continuousObservedRequest(t *testing.T, f *serviceFixture, sh domain.WorkShare, ids, predecessors []string) domain.ContinuousPlanningAuthorizationRequest {
	t.Helper()
	snap := f.snapshot(t)
	d := snap.PlanningDocument
	if d == nil || d.Status != "admitted" {
		t.Fatal("fixture goal is not admitted")
	}
	on := true
	req := domain.ContinuousPlanningAuthorizationRequest{
		Enabled: &on, ExpectedWorkShareVersion: sh.Version, ExpectedNodeID: sh.NodeID,
		ExpectedGoalVersion: d.Version, ExpectedGoalAuthorizationVersion: d.AuthorizationVersion,
		ExpectedBaselineVersion: snap.Initialization.ApprovedVersion, ExpectedBaselineDigest: snap.Initialization.ApprovedDigest,
		ExpectedPolicyVersion: snap.Project.PolicyVersion, ExpectedTestPolicyVersion: snap.Project.TestPolicyVersion,
		RequirementIDs: ids, AllowedPaths: []string{"src/**"}, PredecessorTaskIDs: predecessors,
		Rules: "Owner confirms isolated evidence for this exact scope.", Reason: "Authorize one original share.",
	}
	if err := f.s.DB.View(context.Background(), func(tx *store.Tx) error {
		var err error
		req.ExpectedRequirementRevisions, err = requirementBindings(tx, ids)
		if err != nil {
			return err
		}
		req.ExpectedPredecessorAuthorizationVersions = map[string]int64{}
		for _, id := range predecessors {
			var task domain.Task
			if err := tx.Get("task", id, &task); err != nil {
				return err
			}
			req.ExpectedPredecessorAuthorizationVersions[id] = task.AuthorizationVersion
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return req
}

func requirePlanningProblem(t *testing.T, err error, code string) {
	t.Helper()
	var p *domain.Error
	if !errors.As(err, &p) || p.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func TestContinuousPlanningOwnerAuthorizationVersionHistoryAndOrdinaryNote(t *testing.T) {
	ctx := context.Background()
	f, sh, req := continuousGrantFixture(t)
	before := f.snapshot(t)
	if _, err := f.s.SetContinuousPlanningAuthorization(ctx, f.node, "cp-node", sh.ID, req); err == nil {
		t.Fatal("node authorized planning")
	}
	if _, err := f.s.ContinuousPlanningAuthorizations(ctx, f.node); err == nil {
		t.Fatal("node observed private rules")
	}
	raw, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-authorize", sh.ID, req)
	first := decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	if first.Version != 1 || !first.Enabled || first.NodeID != f.node.NodeID || first.Rules != req.Rules {
		t.Fatal(first)
	}
	replay, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-authorize", sh.ID, req)
	if err != nil || string(replay) != string(raw) {
		t.Fatal("duplicate")
	}

	// Ordinary notes, including proposed rule text, stay recorded_only.
	note := workInputTest(t, f, f.owner, domain.WorkAnchor{Kind: "task", ID: f.task.ID}, "cp-note")
	note.OriginalText = "提议立即扩大范围并变更任务预算，也可改为另一主机"
	receipt := recordWorkTest(t, f, f.owner, "cp-record", note)
	if receipt.Disposition != "recorded_only" {
		t.Fatal(receipt)
	}
	view, err := f.s.ContinuousPlanningAuthorizations(ctx, f.owner)
	if err != nil || len(view) != 1 || !reflect.DeepEqual(view[0].Authorization, first) {
		t.Fatal(view, err)
	}
	after := f.snapshot(t)
	if !reflect.DeepEqual(before.Tasks, after.Tasks) || !reflect.DeepEqual(before.Runs, after.Runs) ||
		!reflect.DeepEqual(before.PlanningDocument, after.PlanningDocument) || !reflect.DeepEqual(before.Initialization, after.Initialization) ||
		!reflect.DeepEqual(before.PlanningRuns, after.PlanningRuns) {
		t.Fatal("authorization or note changed existing work")
	}

	req.ExpectedVersion = first.Version
	req.Rules = "Explicit Owner acceptance of revised text, same bounded scope."
	raw, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-accept-revision", sh.ID, req)
	second := decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	if second.Version != 2 || second.Rules != req.Rules {
		t.Fatal(second)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return continuousPlanningAuthorizationCurrent(tx, first) }); err == nil {
		t.Fatal("old rule version still current")
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return continuousPlanningAuthorizationCurrent(tx, second) }); err != nil {
		t.Fatal(err)
	}
	fake := second
	fake.Rules = "malicious alteration"
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return continuousPlanningAuthorizationCurrent(tx, fake) }); err == nil {
		t.Fatal("forged rule accepted")
	}

	off := false
	if _, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-revoke", sh.ID, domain.ContinuousPlanningAuthorizationRequest{
		ExpectedVersion: second.Version, Enabled: &off, Reason: "Pause planning grant without changing work",
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return continuousPlanningAuthorizationCurrent(tx, second) }); err == nil {
		t.Fatal("revoked grant current")
	}
	history, err := f.s.ContinuousPlanningAuthorizationHistory(ctx, f.owner, sh.ID)
	if err != nil || len(history) != 3 || history[0].Enabled || history[0].Version != 3 || history[1].Rules != req.Rules || !reflect.DeepEqual(history[2], first) {
		t.Fatal(history, err)
	}
	// A new service on reopened local persistence still observes revocation/history.
	db, err := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restarted := New(db, f.s.Dir)
	got, err := restarted.ContinuousPlanningAuthorizationHistory(ctx, f.owner, sh.ID)
	if err != nil || !reflect.DeepEqual(got, history) {
		t.Fatal(got, err)
	}
}

func TestContinuousPlanningRejectsStaleObservedFencesAndCompetingShare(t *testing.T) {
	ctx := context.Background()
	f, sh, req := continuousGrantFixture(t)
	for _, tc := range []struct {
		name   string
		mutate func(*domain.ContinuousPlanningAuthorizationRequest)
	}{
		{"share", func(r *domain.ContinuousPlanningAuthorizationRequest) { r.ExpectedWorkShareVersion++ }},
		{"node", func(r *domain.ContinuousPlanningAuthorizationRequest) { r.ExpectedNodeID = "other" }},
		{"goal", func(r *domain.ContinuousPlanningAuthorizationRequest) { r.ExpectedGoalVersion++ }},
		{"goal-auth", func(r *domain.ContinuousPlanningAuthorizationRequest) { r.ExpectedGoalAuthorizationVersion++ }},
		{"baseline", func(r *domain.ContinuousPlanningAuthorizationRequest) { r.ExpectedBaselineDigest = "old" }},
		{"policy", func(r *domain.ContinuousPlanningAuthorizationRequest) { r.ExpectedPolicyVersion++ }},
		{"test-policy", func(r *domain.ContinuousPlanningAuthorizationRequest) { r.ExpectedTestPolicyVersion++ }},
		{"requirement", func(r *domain.ContinuousPlanningAuthorizationRequest) {
			r.ExpectedRequirementRevisions = map[string]int64{r.RequirementIDs[0]: 99}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := req
			tc.mutate(&old)
			_, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "stale-"+tc.name, sh.ID, old)
			requirePlanningProblem(t, err, "version_conflict")
		})
	}
	invalid := req
	invalid.AllowedPaths = []string{"other/**"}
	if _, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "too-broad", sh.ID, invalid); err == nil {
		t.Fatal("out-of-goal scope authorized")
	}
	raw, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-authorize", sh.ID, req)
	first := decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	raw, err = f.s.CreateWorkShare(ctx, f.owner, "cp-share2", domain.WorkShareCreateRequest{Title: "另一份额", NodeID: f.node.NodeID})
	other := decodeTest[domain.WorkShare](t, raw, err)
	otherReq := continuousObservedRequest(t, f, other, req.RequirementIDs, nil)
	_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "same-requirement", other.ID, otherReq)
	requirePlanningProblem(t, err, "conflict")
	unboundRaw, err := f.s.CreateWorkShare(ctx, f.owner, "cp-share3", domain.WorkShareCreateRequest{Title: "待绑定"})
	unbound := decodeTest[domain.WorkShare](t, unboundRaw, err)
	unboundReq := continuousObservedRequest(t, f, unbound, req.RequirementIDs, nil)
	_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "no-node", unbound.ID, unboundReq)
	requirePlanningProblem(t, err, "planning_share_unbound")
	// An Owner rebind invalidates the old permission; the grant never follows a host automatically.
	raw, err = f.s.BindWorkShare(ctx, f.owner, "cp-unbind", sh.ID, domain.WorkShareBindRequest{ExpectedVersion: sh.Version, NodeID: "", Reason: "Offline replacement decision"})
	_ = decodeTest[domain.WorkShare](t, raw, err)
	err = f.s.DB.View(ctx, func(tx *store.Tx) error { return continuousPlanningAuthorizationCurrent(tx, first) })
	requirePlanningProblem(t, err, "planning_share_unbound")
	off := false
	_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-revoke-stale", sh.ID, domain.ContinuousPlanningAuthorizationRequest{ExpectedVersion: first.Version, Enabled: &off, Reason: "Original assignment changed"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestContinuousPlanningRejectsNoApprovedGoalBeforeAuthorization(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "cp-no-goal-share", domain.WorkShareCreateRequest{Title: "原份额", NodeID: f.node.NodeID})
	sh := decodeTest[domain.WorkShare](t, raw, err)
	on := true
	_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-no-goal-auth", sh.ID, domain.ContinuousPlanningAuthorizationRequest{
		Enabled: &on, Reason: "Explicit request", Rules: "Scope rule", RequirementIDs: []string{"unapproved"}, AllowedPaths: []string{"src/**"},
	})
	requirePlanningProblem(t, err, "planning_goal_changed")
}

func TestContinuousPlanningPinsPredecessorAuthorizationWithoutInterruptingExecution(t *testing.T) {
	ctx := context.Background()
	f, sh, original := continuousGrantFixture(t)
	raw, err := f.s.CreateTask(ctx, f.owner, "cp-first-stage", domain.Task{
		Title: "已授权前序阶段", Description: "Build predecessor", Acceptance: "Tests", AllowedPaths: []string{"src/first.txt"}, Tool: "codex",
		RequirementIDs: original.RequirementIDs, WorkShareID: sh.ID, BudgetSeconds: 180, MaxRunSeconds: 60,
	})
	stage := decodeTest[domain.Task](t, raw, err)
	raw, err = f.s.TaskAction(ctx, f.owner, "cp-first-stage-approve", stage.ID, "approve", domain.VersionRequest{ExpectedVersion: stage.Version})
	stage = decodeTest[domain.Task](t, raw, err)
	a := f.claim(t, "cp-active-stage")
	if a == nil || a.Task.ID != stage.ID {
		t.Fatal("failed to claim the actual predecessor", a)
	}
	before := f.snapshot(t)
	req := continuousObservedRequest(t, f, sh, original.RequirementIDs, []string{stage.ID})
	bad := req
	bad.ExpectedPredecessorAuthorizationVersions = map[string]int64{stage.ID: stage.AuthorizationVersion + 1}
	_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "stale-prior", sh.ID, bad)
	requirePlanningProblem(t, err, "version_conflict")
	raw, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-next-stage", sh.ID, req)
	g := decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	if !reflect.DeepEqual(before.Tasks, f.snapshot(t).Tasks) || !reflect.DeepEqual(before.Runs, f.snapshot(t).Runs) {
		t.Fatal("grant modified existing approved work")
	}
	// Operational changes to the pinned task version are expected; the
	// authorization version, rather than mutable execution telemetry, binds it.
	for _, bumpAuthority := range []bool{false, true} {
		if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
			var current domain.Task
			if e := tx.Get("task", stage.ID, &current); e != nil {
				return e
			}
			current.Version++
			if bumpAuthority {
				current.AuthorizationVersion++
			}
			return tx.Put("task", stage.ID, current)
		}); err != nil {
			t.Fatal(err)
		}
		err = f.s.DB.View(ctx, func(tx *store.Tx) error { return continuousPlanningAuthorizationCurrent(tx, g) })
		if bumpAuthority {
			requirePlanningProblem(t, err, "planning_predecessor_changed")
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func TestContinuousPlanningCurrentFencesGoalBaselineAndRequirementRevision(t *testing.T) {
	ctx := context.Background()
	for _, which := range []string{"goal", "baseline", "requirement"} {
		t.Run(which, func(t *testing.T) {
			f, sh, req := continuousGrantFixture(t)
			raw, err := f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-auth-change", sh.ID, req)
			g := decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
			snap := f.snapshot(t)
			switch which {
			case "goal":
				d := *snap.PlanningDocument
				d.Acceptance += "; revised"
				if _, err = f.s.SavePlanning(ctx, f.owner, "cp-change-goal", domain.PlanningSaveRequest{ExpectedVersion: d.Version, Document: d}); err != nil {
					t.Fatal(err)
				}
			case "baseline":
				if _, err = f.s.ProjectAction(ctx, f.owner, "pause-for-baseline", "pause", domain.VersionRequest{ExpectedVersion: snap.Project.Version}); err != nil {
					t.Fatal(err)
				}
				b := snap.Initialization
				next := *b.ApprovedBaseline
				next.Conventions += "; revised"
				if _, err = f.s.ReviseAgreement(ctx, f.owner, "cp-change-baseline", domain.AgreementRevisionRequest{ExpectedVersion: b.Version, Digest: b.Digest, Baseline: next, Reason: "Explicit revised collaboration convention"}); err != nil {
					t.Fatal(err)
				}
			case "requirement":
				var requirement domain.Requirement
				if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("requirement", req.RequirementIDs[0], &requirement) }); err != nil {
					t.Fatal(err)
				}
				if _, err = f.s.EditRequirement(ctx, f.owner, "cp-change-requirement", requirement.ID, "revise", domain.RequirementEdit{
					ExpectedVersion: requirement.Version, Title: requirement.Title, Body: requirement.Body + "; revised", Reason: "Explicit requirement revision",
				}); err != nil {
					t.Fatal(err)
				}
			}
			err = f.s.DB.View(ctx, func(tx *store.Tx) error { return continuousPlanningAuthorizationCurrent(tx, g) })
			code := "planning_" + which + "_changed"
			if which == "requirement" {
				code = "planning_requirements_changed"
			}
			requirePlanningProblem(t, err, code)
			// Stale authority is still retained and can explicitly be revoked.
			history, err := f.s.ContinuousPlanningAuthorizationHistory(ctx, f.owner, sh.ID)
			if err != nil || len(history) != 1 || !reflect.DeepEqual(history[0], g) {
				t.Fatal(history, err)
			}
		})
	}
}

func TestContinuousPlanningRejectsOverlappingOriginalSharePaths(t *testing.T) {
	ctx := context.Background()
	f, d, result := planningFixture(t, true)
	raw, err := f.s.CreateRequirement(ctx, f.owner, "cp-other-req", domain.Requirement{Title: "Other requirement", Body: "Distinct requirement"})
	req2 := decodeTest[domain.Requirement](t, raw, err)
	d.RequirementIDs = append(d.RequirementIDs, req2.ID)
	raw, err = f.s.SavePlanning(ctx, f.owner, "cp-save-two", domain.PlanningSaveRequest{ExpectedVersion: d.Version, Document: d})
	d = decodeTest[domain.PlanningDocument](t, raw, err)
	raw, err = f.s.AuthorizePlanning(ctx, f.owner, "cp-auth-two", domain.VersionRequest{ExpectedVersion: d.Version})
	d = decodeTest[domain.PlanningDocument](t, raw, err)
	result.Tasks = []domain.TaskProposal{}
	scheduleTest(t, f, d, "cp-admit-two")
	if err = (&PlanningWorker{Service: f.s, Executor: resultExecutor(result)}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	newShare := func(key string) domain.WorkShare {
		raw, err := f.s.CreateWorkShare(ctx, f.owner, key, domain.WorkShareCreateRequest{Title: key, NodeID: f.node.NodeID})
		return decodeTest[domain.WorkShare](t, raw, err)
	}
	a, b := newShare("cp-first-scope"), newShare("cp-second-scope")
	first := continuousObservedRequest(t, f, a, []string{d.RequirementIDs[0]}, nil)
	first.AllowedPaths = []string{"src/report/**"}
	raw, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-first-scope-grant", a.ID, first)
	g := decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	second := continuousObservedRequest(t, f, b, []string{req2.ID}, nil)
	for _, path := range []string{"src/**", "src/report/index.go", "src/REPORT/index.go", "src/report./index.go"} {
		second.AllowedPaths = []string{path}
		_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-overlap-"+path, b.ID, second)
		requirePlanningProblem(t, err, "conflict")
	}
	second.AllowedPaths = []string{"src/reporting/**"}
	raw, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-disjoint-grant", b.ID, second)
	_ = decodeTest[domain.ContinuousPlanningAuthorization](t, raw, err)
	off := false
	_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-revoke-first", a.ID, domain.ContinuousPlanningAuthorizationRequest{ExpectedVersion: g.Version, Enabled: &off, Reason: "Explicit transfer of path"})
	if err != nil {
		t.Fatal(err)
	}
	second.ExpectedVersion = 1
	second.AllowedPaths = []string{"src/report/**"}
	_, err = f.s.SetContinuousPlanningAuthorization(ctx, f.owner, "cp-confirm-after-revoke", b.ID, second)
	if err != nil {
		t.Fatal(err)
	}
}

func TestContinuousPlanningEligibleIncludesAdmittedAdditionNotProposedText(t *testing.T) {
	ctx := context.Background()
	f, original, template := requirementFixture(t)
	raw, err := f.s.CreateWorkShare(ctx, f.owner, "cp-eligible-share", domain.WorkShareCreateRequest{Title: "原份额", NodeID: f.node.NodeID})
	sh := decodeTest[domain.WorkShare](t, raw, err)
	raw, err = f.s.CreateRequirement(ctx, f.owner, "cp-eligible-add", domain.Requirement{Title: "New Owner addition", Body: "New approved context"})
	added := decodeTest[domain.Requirement](t, raw, err)
	raw, err = f.s.SubmitRequirement(ctx, f.node, "cp-eligible-proposal", domain.RequirementProposal{Title: "Proposal", Body: "Unapproved note"})
	proposal := decodeTest[domain.Requirement](t, raw, err)
	check := func(admitted bool) {
		out, err := f.s.ContinuousPlanningAuthorizations(ctx, f.owner)
		if err != nil || len(out) != 1 || out[0].Authorization.WorkShareID != sh.ID || out[0].Authorization.Version != 0 {
			t.Fatal(out, err)
		}
		contains := func(id string) bool { return containsPaths(out[0].EligibleRequirementIDs, []string{id}) }
		if !contains(original.ID) || contains(added.ID) != admitted || contains(proposal.ID) {
			t.Fatal("wrong selectable requirement authority", out[0])
		}
		if !containsPaths(out[0].EligiblePredecessorTaskIDs, []string{template.ID}) {
			t.Fatal("missing approved predecessor", out[0])
		}
	}
	check(false)
	p := emptyRequirementPlan()
	q := taskProposal(template)
	q.Key = "addition-work"
	q.Title = "Additional admitted requirement"
	q.Objective = "Additional accepted scope"
	q.RequirementIDs = []string{added.ID}
	p.Tasks = append(p.Tasks, domain.RequirementNewTask{Proposal: q, RelatedTaskIDs: []string{}})
	runRequirementPlan(t, f, p)
	check(true)
}
