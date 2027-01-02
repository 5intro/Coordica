package app

import (
	"context"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestPythonBytecodeParameterCorrectionReverifiesSameCandidate(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil {
		python, err = exec.LookPath("python3")
	}
	if err != nil {
		t.Skip("native Python unavailable")
	}
	t.Setenv("PYTHONDONTWRITEBYTECODE", "")
	t.Setenv("PYTHONPYCACHEPREFIX", "")
	ctx := context.Background()
	f := newITFixture(t)
	// Import a real tracked Python file from the candidate. The fixture's
	// source body is the identifier "implemented"; give it that binding.
	// Python writes a genuine __pycache__ side effect without -B.
	code := "import importlib.util; s=importlib.util.spec_from_file_location('feature','src/feature.py'); m=importlib.util.module_from_spec(s); m.implemented=True; s.loader.exec_module(m); print('business checks passed')"
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		p.Checks = []domain.Check{{Name: "python business", Command: python, Args: []string{"-I", "-c", code}, TimeoutSeconds: 30}}
		otherOS := "windows"
		if runtime.GOOS == "windows" {
			otherOS = "linux"
		}
		for _, suite := range []domain.TestSuite{
			{ID: "applicable", Stage: "merge", Enabled: true, MatchPaths: []string{"src/**"}, Platforms: []string{runtime.GOOS}, Checks: []domain.Check{{Name: "fixture", Command: python, Args: []string{"-B", "-c", "print('applicable suite')"}, TimeoutSeconds: 30}}},
			{ID: "unrelated-platform", Stage: "merge", Enabled: true, MatchPaths: []string{"unrelated/**"}, Platforms: []string{otherOS}, Checks: []domain.Check{{Name: "fixture", Command: python, Args: []string{"-B", "-c", "print('unrelated suite')"}, TimeoutSeconds: 30}}},
		} {
			if e = tx.Put("test_suite", suite.ID, suite); e != nil {
				return e
			}
		}
		return tx.Put("project", p.ID, p)
	}); err != nil {
		t.Fatal(err)
	}
	seedCurrentPolicyBaseline(t, f.s)
	f.implement(t, "src/feature.py")
	before := f.snapshot(t)
	original, task := before.Candidates[0], before.Tasks[0]
	if original.State != "rejected" || task.HoldReason != "check_configuration" || original.CheckPlan == nil || len(original.Checks) != 2 ||
		!original.Checks[0].Passed || original.Checks[0].ExitCode != 0 || !strings.Contains(original.Checks[0].Output, "business checks passed") {
		t.Fatal("successful business command did not preserve its separate configuration failure", original, task)
	}
	var failed domain.Run
	for _, r := range before.Runs {
		if r.Kind == "validation" {
			failed = r
		}
	}
	if failed.State != "failed" || failed.FailureKind != "check_outputs" || !failed.Quiescent || !strings.Contains(failed.Detail, "__pycache__") {
		t.Fatal("actual Python generated output was not classified separately", failed)
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "unsafe-resume", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); err == nil {
		t.Fatal("ordinary resume would redispatch development")
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "premature-reverify", task.ID, "retry-checks", domain.VersionRequest{ExpectedVersion: task.Version}); err == nil {
		t.Fatal("unchanged check plan accepted")
	}
	raw, err := f.s.ProjectAction(ctx, f.owner, "pause-for-checks", "pause", domain.VersionRequest{ExpectedVersion: before.Project.Version})
	p := itDecode[domain.Project](t, raw, err)
	checks := slices.Clone(p.Checks)
	checks[0].Args = append([]string{"-B"}, checks[0].Args...)
	req := domain.ProjectPolicyRequest{ExpectedVersion: p.Version, Checks: checks, ProtectedPaths: p.ProtectedPaths}
	if _, err = f.s.ReviseCheckParameters(ctx, f.node, "unauthorized-parameter", req); err == nil {
		t.Fatal("Runner changed check policy")
	}
	bad := req
	bad.Checks = slices.Clone(req.Checks)
	bad.Checks[0].OutputPaths = []string{"**"}
	if _, err = f.s.ReviseCheckParameters(ctx, f.owner, "bad-parameter", bad); err == nil {
		t.Fatal("broad output policy accepted")
	}
	raw, err = f.s.ReviseCheckParameters(ctx, f.owner, "add-python-b", req)
	p = itDecode[domain.Project](t, raw, err)
	if p.PolicyVersion != before.Project.PolicyVersion || p.TestPolicyVersion != before.Project.TestPolicyVersion+1 {
		t.Fatal("parameter correction changed normative policy or failed to version checks", p)
	}
	_, err = f.s.ProjectAction(ctx, f.owner, "resume-after-checks", "resume", domain.VersionRequest{ExpectedVersion: p.Version})
	if err != nil {
		t.Fatal(err)
	}
	corrected := f.snapshot(t)
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error {
		actualProject, e := getProject(tx)
		if e != nil {
			return e
		}
		if _, fixed, e := fixedParameterCheckPlan(tx, original, actualProject); e != nil || !fixed {
			t.Fatal("contiguous narrow correction did not prove the fixed plan", fixed, e)
		}
		// An additional suite-policy version has no matching narrow revision.
		actualProject.TestPolicyVersion++
		if _, fixed, e := fixedParameterCheckPlan(tx, original, actualProject); e != nil || fixed {
			t.Fatal("unrelated suite update reused stale suite selection", fixed, e)
		}
		// Rebuilding with unknown paths would erroneously select the unrelated
		// OS-specific suite and stop progress; the fixed plan avoids this only
		// with an exact narrow-policy history.
		suites, e := store.List[domain.TestSuite](tx, "test_suite")
		if e != nil {
			return e
		}
		if _, e = mergeCheckPlan(actualProject, suites, nil, false); e == nil {
			t.Fatal("fixture did not reproduce conservative unrelated-platform rejection")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(corrected.Initialization, before.Initialization) || !reflect.DeepEqual(corrected.Candidates[0], original) {
		t.Fatal("parameter correction rewrote approved baseline or original rejection")
	}
	raw, err = f.s.TaskAction(ctx, f.owner, "same-candidate-reverify", task.ID, "retry-checks", domain.VersionRequest{ExpectedVersion: corrected.Tasks[0].Version})
	task = itDecode[domain.Task](t, raw, err)
	after := f.snapshot(t)
	c := after.Candidates[0]
	if len(c.CheckPlan.Checks) != 2 || c.CheckPlan.Checks[1].Name != "applicable/fixture" ||
		!sameChecks(c.CheckPlan.Checks[1:], original.CheckPlan.Checks[1:]) || !sameStrings(c.CheckPlan.OutputPaths, original.CheckPlan.OutputPaths) {
		t.Fatal("reverify widened or dropped the original fixed suite selection", c.CheckPlan)
	}
	if c.ID != original.ID || c.Commit != original.Commit || c.Head != original.Head || c.Main != original.Main || c.SourceRunID != original.SourceRunID ||
		c.State != "prechecking" || c.CheckPlan.Digest == original.CheckPlan.Digest || task.HoldReason != "" || task.Repairs != 0 || task.Retries != 0 || len(after.Runs) != len(before.Runs) {
		t.Fatal("reverify did not preserve exact candidate/source/counters", c, task)
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "same-candidate-reverify-again", task.ID, "retry-checks", domain.VersionRequest{ExpectedVersion: task.Version}); err == nil {
		t.Fatal("duplicate reverify admitted")
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	after = f.snapshot(t)
	c = after.Candidates[0]
	if c.State != "reviewing" || c.Commit != original.Commit || c.CheckRunID == "" || c.Review != nil || len(after.Runs) != len(before.Runs)+1 ||
		!domain.ChecksPassed(c.CheckPlan.Checks, c.Checks) {
		t.Fatal("actual corrected Python check did not pass on original candidate", c, after.Runs)
	}
	for _, r := range after.Runs {
		if r.ID == failed.ID && !reflect.DeepEqual(r, failed) {
			t.Fatal("old validation evidence was rewritten", r)
		}
	}
	// A later unrelated text-only agreement revision must carry the correction
	// forward without requiring a new initialization or losing the original.
	review := f.claim(t, "review")
	if review.Run.Base != original.Commit || review.Run.ID == original.SourceRunID {
		t.Fatal("fresh independent review did not receive original candidate", review)
	}
	bundle, err := f.w.InputBundle(ctx, review.Run)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "review")
	if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(original.Commit), work); err != nil {
		t.Fatal(err)
	}
	patch, err := f.g.DiffPatch(ctx, work, gitops.OID(original.Main), gitops.OID(original.Commit))
	if err != nil || !strings.Contains(string(patch), "src/feature.py") {
		t.Fatal("review lost fixed source patch", string(patch), err)
	}
	_, err = f.s.Complete(ctx, f.node, ID("review_"), review.Run.ID, domain.CompleteRequest{
		Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: ID("review-session_"),
		Review: testReview(review, domain.Review{Candidate: original.Commit, Verdict: "approve", Summary: "Fixed fixture accepted", Findings: []string{}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	after = f.snapshot(t)
	if after.Candidates[0].State != "landed" || after.Candidates[0].Commit != original.Commit {
		t.Fatal("corrected same candidate did not reach integration", after.Candidates)
	}
	if _, err = f.s.ProjectAction(ctx, f.owner, "pause-for-agreement", "pause", domain.VersionRequest{ExpectedVersion: after.Project.Version}); err != nil {
		t.Fatal(err)
	}
	initial := after.Initialization
	next := *initial.ApprovedBaseline
	next.Conventions += " Refined naming convention."
	raw, err = f.s.ReviseAgreement(ctx, f.owner, "agreement-after-bytecode", domain.AgreementRevisionRequest{
		ExpectedVersion: initial.Version, Digest: initial.Digest, Baseline: next, Reason: "Text-only agreement change",
	})
	revised := itDecode[domain.Initialization](t, raw, err)
	if revised.Version != initial.Version+1 {
		t.Fatal("agreement revision failed", revised)
	}
	if err = f.s.DB.View(ctx, func(tx *store.Tx) error { return baselineGate(tx, nil, false) }); err != nil {
		t.Fatal("check parameter correction lost during approved agreement revision", err)
	}
}

func TestPythonBytecodeCorrectionRejectsOtherPolicyChanges(t *testing.T) {
	base := domain.Check{Name: "tests", Command: `C:\Program Files\Python\python.exe`, Args: []string{"-m", "unittest"}, TimeoutSeconds: 30, RequiredPaths: []string{"src"}}
	valid := base
	valid.Args = []string{"-B", "-m", "unittest"}
	if !pythonBytecodeCorrection(base, valid) {
		t.Fatal("Windows Python path or -B not accepted")
	}
	for _, selector := range []string{"-3.12", "-3.12-64", "-V:3.12", "-V:PythonCore/3.12"} {
		old := base
		old.Command = "py.exe"
		old.Args = []string{selector, "-m", "unittest"}
		next := old
		next.Args = []string{selector, "-B", "-m", "unittest"}
		if !pythonBytecodeCorrection(old, next) {
			t.Fatal("known launcher selector was not preserved", selector)
		}
		next.Args = []string{"-B", selector, "-m", "unittest"}
		if pythonBytecodeCorrection(old, next) {
			t.Fatal("interpreter selection was moved", selector)
		}
	}
	for _, bad := range []domain.Check{
		{Name: base.Name, Command: base.Command, Runtime: "python", Args: valid.Args, TimeoutSeconds: base.TimeoutSeconds, RequiredPaths: base.RequiredPaths},
		{Name: base.Name, Command: base.Command, Args: []string{"-B", "-c", "pass"}, TimeoutSeconds: base.TimeoutSeconds, RequiredPaths: base.RequiredPaths},
		{Name: base.Name, Command: base.Command, Args: valid.Args, TimeoutSeconds: base.TimeoutSeconds, RequiredPaths: base.RequiredPaths, OutputPaths: []string{"**"}},
	} {
		if pythonBytecodeCorrection(base, bad) {
			t.Fatal("unrelated check policy change accepted", bad)
		}
	}
}
