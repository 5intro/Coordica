package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestNarrowCheckParametersAllowStoppedFixedPeerCandidate(t *testing.T) {
	for _, mode := range []string{"safe", "review-started", "review-completed"} {
		t.Run(mode, func(t *testing.T) { checkParallelCorrection(t, mode) })
	}
}
func checkParallelCorrection(t *testing.T, mode string) {

	ctx := context.Background()
	python, err := exec.LookPath("python")
	if err != nil {
		python, err = exec.LookPath("python3")
	}
	if err != nil {
		t.Skip("native Python unavailable")
	}
	t.Setenv("PYTHONDONTWRITEBYTECODE", "")
	t.Setenv("PYTHONPYCACHEPREFIX", "")
	f := newITFixture(t)
	// The first candidate really generates an undeclared cache; the peer does
	// not include feature.py and passes the same baseline command unchanged.
	code := "from pathlib import Path; import importlib.util; p=Path('src/feature.py'); p.exists() and exec(\"s=importlib.util.spec_from_file_location('feature',str(p)); m=importlib.util.module_from_spec(s); m.implemented=True; s.loader.exec_module(m)\"); print('business checks passed')"
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		p.Checks = []domain.Check{{Name: "python", Command: python, Args: []string{"-I", "-c", code}, TimeoutSeconds: 30}}
		return tx.Put("project", p.ID, p)
	}); err != nil {
		t.Fatal(err)
	}
	seedCurrentPolicyBaseline(t, f.s)
	f.implement(t, "src/feature.py")
	original := f.candidate(t)
	if original.State != "rejected" || f.snapshot(t).Tasks[0].HoldReason != "check_configuration" {
		t.Fatal("first real candidate did not hit cache configuration block")
	}
	raw, err := f.s.CreateTask(ctx, f.owner, "peer-task", domain.Task{Title: "Peer implementation", Description: "Add peer", Acceptance: "Peer file exists", AllowedPaths: []string{"src/peer.py"}, Tool: "codex", BudgetSeconds: 14400, MaxRunSeconds: 3600, MaxRepairs: 2, MaxRetries: 2})
	peerTask := itDecode[domain.Task](t, raw, err)
	_, err = f.s.TaskAction(ctx, f.owner, "peer-approve", peerTask.ID, "approve", domain.VersionRequest{ExpectedVersion: peerTask.Version})
	if err != nil {
		t.Fatal(err)
	}
	// Real claim, immutable Git bundle, task completion and precheck; no
	// synthetic insertion of peer candidate or run rows.
	a := f.claim(t, "implement")
	if a.Task.ID != peerTask.ID {
		t.Fatal("wrong task", a.Task.ID)
	}
	bundle, err := f.w.InputBundle(ctx, a.Run)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "peer-work")
	if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(a.Run.Base), work); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(work, "src", "peer.py"), []byte("print('peer')\n"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitAll(ctx, work, "peer implementation", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	materialPath := filepath.Join(t.TempDir(), "peer.bundle")
	if _, err = f.g.CreateBundle(ctx, work, gitops.OID(a.Run.Base), head, materialPath); err != nil {
		t.Fatal(err)
	}
	material, err := os.Open(materialPath)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := f.s.UploadArtifact(ctx, f.node, a.Run.ID, material)
	material.Close()
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.Complete(ctx, f.node, "peer-complete", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", Head: string(head), ArtifactID: artifact.ID, SessionID: "peer-implementation", Quiescent: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	snap := f.snapshot(t)
	var peer domain.Candidate
	for _, c := range snap.Candidates {
		if c.TaskID == peerTask.ID {
			peer = c
		}
	}
	if peer.State != "reviewing" || peer.Review != nil || peer.CheckRunID == "" {
		t.Fatal("peer did not reach stopped awaiting-review state", peer)
	}
	for _, r := range snap.Runs {
		if !r.Quiescent || r.FinishedAt == nil {
			t.Fatal("unexpected active runtime", r)
		}
	}
	if mode != "safe" {
		r := f.claim(t, "review")
		if r.Run.CandidateID != peer.ID {
			t.Fatal("wrong review", r.Run)
		}
		if mode == "review-completed" {
			_, err = f.s.Complete(ctx, f.node, "peer-reviewed", r.Run.ID, domain.CompleteRequest{Generation: r.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: "peer-review", Review: testReview(r, domain.Review{Candidate: peer.Commit, Verdict: "approve", Summary: "fixture", Findings: []string{}})})
			if err != nil {
				t.Fatal(err)
			}
		}
		snap = f.snapshot(t)
	}
	raw, err = f.s.ProjectAction(ctx, f.owner, "pause-parallel", "pause", domain.VersionRequest{ExpectedVersion: snap.Project.Version})
	p := itDecode[domain.Project](t, raw, err)
	revised := append([]domain.Check{}, p.Checks...)
	revised[0].Args = append([]string{"-B"}, revised[0].Args...)
	req := domain.ProjectPolicyRequest{ExpectedVersion: p.Version, Checks: revised, ProtectedPaths: p.ProtectedPaths}
	paused := f.snapshot(t)
	raw, err = f.s.ReviseCheckParameters(ctx, f.owner, "parallel-correction", req)
	if mode != "safe" {
		if err == nil {
			t.Fatal("an already-started or approved review was reset")
		}
		after := f.snapshot(t)
		if !reflect.DeepEqual(paused.Project, after.Project) || !reflect.DeepEqual(paused.Tasks, after.Tasks) || !reflect.DeepEqual(paused.Candidates, after.Candidates) || !reflect.DeepEqual(paused.Runs, after.Runs) {
			t.Fatal("rejected correction changed authority")
		}
		return
	}
	p = itDecode[domain.Project](t, raw, err)
	after := f.snapshot(t)
	if len(after.Candidates) != 2 || !reflect.DeepEqual(snap.Runs, after.Runs) || !p.Paused || !reflect.DeepEqual(snap.Initialization, after.Initialization) {
		t.Fatal("unexpected baseline/run change", after.Candidates, after.Runs)
	}
	for _, candidate := range after.Candidates {
		if candidate.ID == original.ID && !reflect.DeepEqual(candidate, original) {
			t.Fatal("original rejected candidate changed")
		}
		if candidate.ID == peer.ID && (candidate.Commit != peer.Commit || candidate.State != "prechecking" || candidate.CheckPlan.PolicyVersion != p.TestPolicyVersion || candidate.Review != nil || candidate.CheckRunID != "" || candidate.ApprovedCommit != "") {
			t.Fatal("stopped peer was not reset safely", candidate)
		}
	}
}
