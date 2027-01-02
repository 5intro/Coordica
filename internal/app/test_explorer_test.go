package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

func explorerFixture(t *testing.T, extra ...map[string]string) (*itFixture, string) {
	t.Helper()
	f := newITFixture(t)
	ctx := context.Background()
	seed := filepath.Join(t.TempDir(), "work")
	if err := f.g.Clone(ctx, f.remote, seed); err != nil {
		t.Fatal(err)
	}
	if err := f.g.Checkout(ctx, seed, f.b); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod":                          "module example.test/product\n\ngo 1.23\n",
		"src/example_test.go":             "package src\nimport \"testing\"\nfunc TestWorks(t *testing.T) { if 2+2!=4{t.Fatal(\"bad\")} }\nfunc TestOther(t *testing.T) { t.Fatal(\"must not execute\") }\n",
		"src/widget.test.ts":              "test('widget', ()=> { expect(1).toBe(1) })\n",
		"src/test_refund.py":              "def test_refund():\n    assert True\n",
		"src/private/.env/test_secret.py": "def test_secret(): pass\n",
		"src/example.go":                  "package src\n",
	}
	for _, values := range extra {
		for name, body := range values {
			files[name] = body
		}
	}
	for name, body := range files {
		p := filepath.Join(seed, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	head, err := f.g.CommitAll(ctx, seed, "tests", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	itGit(t, f.g.GitPath, seed, "push", "--", f.remote, head.String()+":refs/heads/main")
	if got, err := f.w.Base(ctx); err != nil || got != head.String() {
		t.Fatal(got, err)
	}
	return f, head.String()
}

func TestSourceExplorerPinnedSourceAndLegacyNodeCompatibility(t *testing.T) {
	f, head := explorerFixture(t)
	c := TestCatalog{Service: f.s}
	ctx := context.Background()
	before := f.snapshot(t)
	page, err := c.SourceIndex(ctx, f.owner, head)
	if err != nil || len(page.Entries) != 4 {
		t.Fatal(page, err)
	}
	var entry domain.TestSourceEntry
	for _, r := range page.Entries {
		if r.Name == "TestWorks" {
			entry = r
		}
		if r.Evidence != nil || r.State == "passed" {
			t.Fatal("source declaration counted as passed", r)
		}
	}
	if entry.ExternalID != "example.test/product/src#TestWorks" || entry.Line != 3 {
		t.Fatal(entry)
	}
	file, err := c.SourceFile(ctx, f.owner, head, entry.Path)
	if err != nil || !strings.Contains(file.Text, "TestWorks") || file.Digest != Hash(file.Text) || file.Redacted {
		t.Fatal(file, err)
	}
	for _, bad := range []string{"../src/example_test.go", "src/private/.env/test_secret.py", "src/example.go"} {
		if _, err = c.SourceFile(ctx, f.owner, head, bad); err == nil {
			t.Fatal("source leak", bad)
		}
	}
	if _, err = c.SourceIndex(ctx, f.node, head); err == nil {
		t.Fatal("remote node got global inventory")
	}
	if _, err = c.SourceFile(ctx, f.node, head, entry.Path); err == nil {
		t.Fatal("node got owner source")
	}
	// A legacy node should still be able to claim normal work. Read-only
	// explorer operations cannot change task count, authorization or run state.
	after := f.snapshot(t)
	if len(before.Tasks) != len(after.Tasks) || len(before.Runs) != len(after.Runs) || before.Project.Version != after.Project.Version {
		t.Fatal("read had scheduling side effects")
	}
	assignment := f.claim(t, "implement")
	if assignment.Run.NodeID != f.node.NodeID {
		t.Fatal("legacy claim broken", assignment.Run.NodeID)
	}
}
func TestSourceExplorerSingleGoCaseUsesRealFixedTestAndNotFullSuite(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("Go missing")
	}
	f, head := explorerFixture(t)
	c := TestCatalog{Service: f.s}
	ctx := context.Background()
	raw, err := f.s.SaveTestSuite(ctx, f.owner, "go-suite", domain.TestSuiteSave{Suite: domain.TestSuite{ID: "go_suite", Name: "Go checks", Stage: "project", Enabled: true, Checks: []domain.Check{{Name: "go-tests", Command: "go", Args: []string{"test", "-json", "-count=1", "./..."}, TimeoutSeconds: 120}}}})
	suite := itDecode[domain.TestSuite](t, raw, err)
	page, err := c.SourceIndex(ctx, f.owner, head)
	if err != nil {
		t.Fatal(err)
	}
	var sel domain.TestSourceEntry
	for _, v := range page.Entries {
		if v.Name == "TestWorks" {
			sel = v
		}
	}
	in := domain.SourceCaseVerificationRequest{Commit: head, Path: sel.Path, CaseID: sel.ID, SuiteID: suite.ID, SuiteVersion: suite.Version, CheckName: "go-tests"}
	bad := in
	bad.SuiteVersion++
	if _, err = c.StartSourceCase(ctx, f.owner, "stale-source", bad); err == nil {
		t.Fatal("version fence")
	}
	if _, err = c.StartSourceCase(ctx, f.node, "node-source", in); err == nil {
		t.Fatal("node scheduled owner check")
	}
	raw, err = c.StartSourceCase(ctx, f.owner, "source-case", in)
	task := itDecode[domain.Task](t, raw, err)
	if task.Verification.Suite.ID == suite.ID || len(task.Verification.Suite.Checks) != 1 || task.Verification.Commit != head {
		t.Fatal(task.Verification)
	}
	raw2, err := c.StartSourceCase(ctx, f.owner, "source-case", in)
	if err != nil || string(raw) != string(raw2) {
		t.Fatal("duplicate task", err)
	}
	resumeITProject(t, f)
	if err := (&VerificationWorker{Integration: f.w}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range f.snapshot(t).Runs {
		if r.TaskID == task.ID {
			found = true
			if r.State != "succeeded" || !r.Quiescent || r.TestReport == nil {
				t.Fatal(r.State, r.Detail, r.TestReport)
			}
			if strings.Contains(r.TestReport.Checks[0].Output, "must not execute") {
				t.Fatal("other test executed")
			}
		}
	}
	if !found {
		t.Fatal("no actual diagnostic run")
	}
	ready, err := f.s.TestReadiness(ctx, f.owner, head)
	if err != nil || ready.Ready {
		t.Fatal("single case substituted for suite", ready, err)
	}
	page, err = c.SourceIndex(ctx, f.owner, head)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Entries {
		switch r.Name {
		case "TestWorks":
			if r.State != "passed" || r.Evidence == nil {
				t.Fatal("actual test evidence missing", r)
			}
		case "TestOther":
			if r.State == "passed" {
				t.Fatal("other test assumed passed", r)
			}
		}
	}
}
func TestSourceExplorerStructuredResultOnly(t *testing.T) {
	stamp := time.Now()
	out := domain.TestSourceIndex{Commit: "fixed", Entries: []domain.TestSourceEntry{{ID: "a", Kind: "go_test", ExternalID: "p#TestA", State: "unrun", Path: "a_test.go"}, {ID: "file", Kind: "file", State: "unreported", Path: "test_a.py"}}}
	check := domain.CheckResult{Name: "suite", Passed: true, ExitCode: 0, Output: `<testsuite><testcase name="python" file="test_a.py" line="1"/></testsuite>`}
	recs := []domain.TestExecution{{ID: "wrong", Commit: "other", RunID: "wrong", CompletedAt: &stamp, Execution: "succeeded", Result: "passed", Source: "suite", Checks: []domain.CheckResult{check}},
		{ID: "fixed", Commit: "fixed", RunID: "run", CompletedAt: &stamp, Execution: "succeeded", Result: "passed", Source: "suite", Checks: []domain.CheckResult{{Name: "plain", Passed: true, Output: "PASS"}, check}}}
	attachSourceResults(&out, recs, map[string]string{"test_a.py": "def test(): pass"})
	if len(out.Entries) != 2 || out.Entries[0].State != "unrun" || out.Entries[1].Name != "python" || out.Entries[1].Evidence.ExecutionID != "fixed" {
		t.Fatal(out)
	}
}

func TestSourceExplorerNarrowCheckRejectsBroaderAndUntrustedSelectors(t *testing.T) {
	for _, args := range [][]string{{"test", "-json", "."}, {"test", "-json", "-exec", "unknown", "./..."}, {"test", "-json", "./other"}, {"test", "-json", "-run", "Other", "./..."}} {
		if _, ok := narrowGoCheck(domain.Check{Command: "go", Args: args}, "src/example_test.go", "TestWorks"); ok {
			t.Fatal(args)
		}
	}
}

func TestSourceExplorerNoMatchingPlatformCaseIsNotVerified(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("Go missing")
	}
	excludedOS := "linux"
	if runtime.GOOS == "linux" {
		excludedOS = "windows"
	}
	f, head := explorerFixture(t, map[string]string{"src/only_" + excludedOS + "_test.go": "package src\nimport \"testing\"\nfunc TestExcluded(t *testing.T) { t.Fatal(\"should never run\") }\n"})
	c := TestCatalog{Service: f.s}
	ctx := context.Background()
	raw, err := f.s.SaveTestSuite(ctx, f.owner, "no-match-suite", domain.TestSuiteSave{Suite: domain.TestSuite{ID: "go_suite", Name: "Go checks", Stage: "project", Enabled: true, Checks: []domain.Check{{Name: "go-tests", Command: "go", Args: []string{"test", "-json", "./..."}, TimeoutSeconds: 120}}}})
	suite := itDecode[domain.TestSuite](t, raw, err)
	page, err := c.SourceIndex(ctx, f.owner, head)
	if err != nil {
		t.Fatal(err)
	}
	var sel domain.TestSourceEntry
	for _, v := range page.Entries {
		if v.Name == "TestExcluded" {
			sel = v
		}
	}
	if sel.ID == "" {
		t.Fatal("excluded declaration should remain inspectable")
	}
	in := domain.SourceCaseVerificationRequest{Commit: head, Path: sel.Path, CaseID: sel.ID, SuiteID: suite.ID, SuiteVersion: suite.Version, CheckName: "go-tests"}
	raw, err = c.StartSourceCase(ctx, f.owner, "excluded-case", in)
	task := itDecode[domain.Task](t, raw, err)
	resumeITProject(t, f)
	if err := (&VerificationWorker{Integration: f.w}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range f.snapshot(t).Runs {
		if r.TaskID == task.ID {
			found = true
			if r.TestReport == nil || len(r.TestReport.Checks) != 1 || r.TestReport.Checks[0].ExitCode != 0 || !r.TestReport.Checks[0].Passed || !strings.Contains(r.TestReport.Checks[0].Output, "no tests to run") {
				t.Fatal("control did not reproduce zero selected tests", r.TestReport, r.Detail)
			}
			if r.State != "failed" || r.FailureKind != "check_configuration" || !strings.Contains(r.Detail, "未执行所选测试") {
				t.Fatal("zero matched tests need explicit configuration diagnosis", r.State, r.FailureKind, r.Detail)
			}
		}
	}
	if !found {
		t.Fatal("missing run")
	}
	for _, t0 := range f.snapshot(t).Tasks {
		if t0.ID == task.ID && (t0.State == "verified" || t0.HoldReason != "check_configuration") {
			t.Fatal("zero matched tests wrongly verified task")
		}
	}
	page, err = c.SourceIndex(ctx, f.owner, head)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range page.Entries {
		if v.Name == "TestExcluded" && (v.State != "unrun" || v.Evidence == nil || v.Evidence.TaskID != task.ID) {
			t.Fatal("no-match attempt not linked", v)
		}
	}
}

func TestSourceExplorerNarrowCheckDisablesGoCache(t *testing.T) {
	for _, args := range [][]string{{"test", "-json", "./..."}, {"test", "-json", "-count=1", "./..."}} {
		check, ok := narrowGoCheck(domain.Check{Command: "go", Args: args}, "src/example_test.go", "TestWorks")
		if !ok || strings.Count(strings.Join(check.Args, " "), "-count=1") != 1 {
			t.Fatal(check, ok)
		}
	}
}
