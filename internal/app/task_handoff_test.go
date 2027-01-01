package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func TestFixedCandidateHandoffPreservesExactStoppedCandidate(t *testing.T) {
	ctx := context.Background()
	f, task, c, _ := blockedAcceptanceFixture(t)
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	target := sf.recoveryNode(t, "new Runner", 2)
	if err := f.s.ReportNodePresence(ctx, target, domain.ClaimRequest{FixedHandoffVersion: domain.FixedHandoffVersion, Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	in := domain.FixedCandidateHandoffRequest{ExpectedVersion: task.Version, CandidateID: c.ID, CandidateVersion: c.Version, ExpectedCommit: c.Commit, ExpectedMain: c.Main, TargetNodeID: target.NodeID, Reason: "Owner transfers stopped work"}
	raw, err := f.w.HandoffFixedCandidate(ctx, f.owner, "handoff", task.ID, in)
	next := itDecode[domain.Task](t, raw, err)
	if next.DevelopmentNodeID != target.NodeID || next.AuthorizationVersion != task.AuthorizationVersion+1 || next.CurrentCandidateID != "" || next.Repairs != task.Repairs+1 || next.State != "ready" || next.HoldReason != "paused" {
		t.Fatal("wrong handoff", next)
	}
	replay, err := f.w.HandoffFixedCandidate(ctx, f.owner, "handoff", task.ID, in)
	if err != nil || string(replay) != string(raw) {
		t.Fatal("duplicate handoff", err)
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "resume-handoff", next.ID, "resume", domain.VersionRequest{ExpectedVersion: next.Version}); err != nil {
		t.Fatal(err)
	}
	if got := sf.recoveryClaim(t, f.node, "old-node", recoveryCapabilities("codex")); got != nil {
		t.Fatal("old node claimed new work")
	}
	base, err := f.w.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, target, "new-owner-run", domain.ClaimRequest{FixedHandoffVersion: domain.FixedHandoffVersion, AssignmentContextVersion: domain.AssignmentContextVersion, Capabilities: recoveryCapabilities("codex")}, base)
	a := itDecode[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Base != c.Commit || a.Run.NodeID != target.NodeID || a.Candidate == nil || a.Candidate.ID != c.ID {
		t.Fatal("fixed input not adopted", a)
	}
	bundle, err := f.w.InputBundle(ctx, a.Run)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(t.TempDir(), "received")
	if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(c.Commit), workspace); err != nil {
		t.Fatal(err)
	}
	if err = f.g.VerifyClean(ctx, workspace, gitops.OID(c.Commit)); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(workspace, "src", "feature.txt")); err != nil || string(b) != "implemented\n" {
		t.Fatal("original content missing", err)
	}
}

func TestFixedCandidateHandoffBeforeReview(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	task, c := f.snapshot(t).Tasks[0], f.candidate(t)
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	target := sf.recoveryNode(t, "other-before-review", 2)
	if err := f.s.ReportNodePresence(ctx, target, domain.ClaimRequest{FixedHandoffVersion: domain.FixedHandoffVersion, Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	in := domain.FixedCandidateHandoffRequest{ExpectedVersion: task.Version, CandidateID: c.ID, CandidateVersion: c.Version, ExpectedCommit: c.Commit, ExpectedMain: c.Main, TargetNodeID: target.NodeID, Reason: "Owner transfers before reviewer begins"}
	raw, err := f.w.HandoffFixedCandidate(ctx, f.owner, "before-review", task.ID, in)
	next := itDecode[domain.Task](t, raw, err)
	after := f.snapshot(t)
	if next.DevelopmentNodeID != target.NodeID || len(after.FixedCandidateHandoffs) != 1 || after.Candidates[0].State != "invalidated" || after.Candidates[0].Commit != c.Commit {
		t.Fatal("lost original candidate")
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "resume", next.ID, "resume", domain.VersionRequest{ExpectedVersion: next.Version}); err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, target, "new-run", domain.ClaimRequest{FixedHandoffVersion: domain.FixedHandoffVersion, AssignmentContextVersion: domain.AssignmentContextVersion, Capabilities: recoveryCapabilities("codex")}, c.Main)
	a := itDecode[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Base != c.Commit || a.Candidate == nil || a.Candidate.ID != c.ID {
		t.Fatal("not at original candidate")
	}
}

func TestFixedHandoffPublishedCandidateTransfersOnlySettledPR(t *testing.T) {
	for _, embedded := range []bool{false, true} {
		t.Run(map[bool]string{false: "member", true: "embedded"}[embedded], func(t *testing.T) {
			ctx := context.Background()
			f, h := nodeDeliveryFixtureWithMode(t, nil, nil, "node_center_merge")
			worker, g := localDelivery(t, f, h)
			sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
			target := sf.recoveryNode(t, "replacement", 2)
			req := domain.ClaimRequest{FixedHandoffVersion: domain.FixedHandoffVersion, Capabilities: recoveryCapabilities("codex"), AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, NodeDeliveryRepository: "owner/repo", NodeCenterMergeVersion: domain.NodeCenterMergeVersion}
			if embedded {
				if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
					var n domain.Node
					if err := tx.Get("node", target.NodeID, &n); err != nil {
						return err
					}
					n.LocalCenter = true
					return tx.Put("node", n.ID, n)
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.s.ReportNodePresence(ctx, target, req); err != nil {
				t.Fatal(err)
			}
			makeRequest := func() domain.FixedCandidateHandoffRequest {
				task, c := f.snapshot(t).Tasks[0], f.candidate(t)
				return domain.FixedCandidateHandoffRequest{ExpectedVersion: task.Version, CandidateID: c.ID, CandidateVersion: c.Version, ExpectedCommit: c.Commit, ExpectedMain: c.Main, TargetNodeID: target.NodeID, Reason: "Owner transfers exact member PR"}
			}
			task := f.snapshot(t).Tasks[0]
			if _, err := f.w.HandoffFixedCandidate(ctx, f.owner, "inflight", task.ID, makeRequest()); err == nil {
				t.Fatal("active delivery was transferred")
			}
			for _, want := range []string{"branch_pending", "pr_pending", "review_wait"} {
				r, err := worker.Advance(ctx, *g)
				if err != nil || r.Stage != want {
					t.Fatalf("delivery %s: %v", r.Stage, err)
				}
				if err = f.s.ReceiveNodeDelivery(ctx, f.node, r); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			// Remote merged result is not an authorized transfer.
			h.merged = true
			if _, err := f.w.HandoffFixedCandidate(ctx, f.owner, "merged", task.ID, makeRequest()); err == nil {
				t.Fatal("already merged PR transferred")
			}
			h.merged = false
			old := f.candidate(t)
			if err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
				var n domain.Node
				if err := tx.Get("node", f.node.NodeID, &n); err != nil {
					return err
				}
				n.Revoked = true
				return tx.Put("node", n.ID, n)
			}); err != nil {
				t.Fatal(err)
			}
			// The source is revoked, but has durable completed-and-stopped evidence.
			in := makeRequest()
			raw, err := f.w.HandoffFixedCandidate(ctx, f.owner, "transfer", task.ID, in)
			next := itDecode[domain.Task](t, raw, err)
			if next.DevelopmentNodeID != target.NodeID {
				t.Fatal("wrong node")
			}
			if err := f.s.DB.View(ctx, func(tx *store.Tx) error {
				var history nodeDeliveryBinding
				if err := tx.Get("node_delivery_history", g.DeliveryID, &history); err != nil {
					return err
				}
				if history.Grant.NodeID != f.node.NodeID {
					t.Fatal("history changed")
				}
				var active nodeDeliveryBinding
				if err := tx.Get("node_delivery", task.ID, &active); !errors.Is(err, domain.ErrNotFound) {
					t.Fatal("old grant still active")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, err = f.s.TaskAction(ctx, f.owner, "resume-transfer", next.ID, "resume", domain.VersionRequest{ExpectedVersion: next.Version}); err != nil {
				t.Fatal(err)
			}
			raw, err = f.s.Claim(ctx, target, "claim-transfer", req, old.Main)
			a := itDecode[*domain.Assignment](t, raw, err)
			if a == nil || a.Run.Base != old.Commit {
				t.Fatal("fixed source lost")
			}
			bundle, err := f.w.InputBundle(ctx, a.Run)
			if err != nil {
				t.Fatal(err)
			}
			workspace := filepath.Join(t.TempDir(), "replacement")
			if err = f.g.CloneSnapshot(ctx, bundle, gitops.OID(old.Commit), workspace); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(filepath.Join(workspace, "src", "feature.txt")); err != nil || string(b) != "implemented\n" {
				t.Fatal("fixed bytes lost", err)
			}
			if err = os.WriteFile(filepath.Join(workspace, "src", "feature.txt"), []byte("repaired\n"), 0600); err != nil {
				t.Fatal(err)
			}
			head, err := f.g.CommitAll(ctx, workspace, "repair original", gitops.Identity{})
			if err != nil {
				t.Fatal(err)
			}
			materialPath := filepath.Join(t.TempDir(), "repair.bundle")
			if _, err = f.g.CreateBundle(ctx, workspace, gitops.OID(a.Run.Base), head, materialPath); err != nil {
				t.Fatal(err)
			}
			material, err := os.Open(materialPath)
			if err != nil {
				t.Fatal(err)
			}
			artifact, err := f.s.UploadArtifact(ctx, target, a.Run.ID, material)
			material.Close()
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.s.Complete(ctx, target, "complete-transfer", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: "succeeded", Head: string(head), ArtifactID: artifact.ID, Quiescent: true}); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 3; i++ {
				if err = f.w.Tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
			var current domain.Candidate
			for _, c := range f.snapshot(t).Candidates {
				if c.ID != old.ID {
					current = c
				}
			}
			if current.Commit == "" || current.Commit == old.Commit || current.Review != nil {
				t.Fatal("new candidate invalid", current)
			}
			if embedded {
				if current.PullRequest == nil || current.PullRequest.Number != 7 || h.creates != 1 || h.merges != 0 {
					t.Fatal("embedded did not retain old PR lease", current)
				}
			} else {
				grant, err := f.s.NextNodeDelivery(ctx, target)
				if err != nil || grant == nil || grant.PreviousHead != old.Commit || grant.Spec.Number != 7 || grant.NodeID != target.NodeID || grant.Spec.Head != current.Commit {
					t.Fatal("member failed to adopt settled previous branch lease", grant, err)
				}
			}
		})
	}
}

func TestFixedCandidateHandoffRequiresExactNewMainAndBoundedRepair(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	c := f.candidate(t)
	task := f.snapshot(t).Tasks[0]
	sf := &serviceFixture{s: f.s, owner: f.owner, node: f.node}
	target := sf.recoveryNode(t, "new main Runner", 2)
	if err := f.s.ReportNodePresence(ctx, target, domain.ClaimRequest{FixedHandoffVersion: domain.FixedHandoffVersion, Capabilities: recoveryCapabilities("codex")}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.DB.Update(ctx, func(tx *store.Tx) error { task.MaxRepairs = 0; task.Repairs = 0; return tx.Put("task", task.ID, task) }); err != nil {
		t.Fatal(err)
	}
	baseDir := filepath.Join(t.TempDir(), "main change")
	if err := f.g.Clone(ctx, f.remote, baseDir); err != nil {
		t.Fatal(err)
	}
	if err := f.g.Checkout(ctx, baseDir, gitops.OID(c.Main)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "other.txt"), []byte("main changed"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := f.g.CommitAll(ctx, baseDir, "main advance", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.g.Publish(ctx, baseDir, f.remote, "refs/heads/main", gitops.OID(c.Main), changed); err != nil {
		t.Fatal(err)
	}
	in := domain.FixedCandidateHandoffRequest{ExpectedVersion: task.Version, CandidateID: c.ID, CandidateVersion: c.Version, ExpectedCommit: c.Commit, ExpectedMain: c.Main, TargetNodeID: target.NodeID, Reason: "Owner reviewed changed main"}
	if _, err = f.w.HandoffFixedCandidate(ctx, f.owner, "no-extra", task.ID, in); err == nil {
		t.Fatal("exhausted allowance silently reset")
	}
	in.ExtraRepair = true
	if _, err = f.w.HandoffFixedCandidate(ctx, f.owner, "no-main", task.ID, in); err == nil {
		t.Fatal("changed main silently accepted")
	}
	in.ExpectedCurrentMain = changed.String()
	raw, err := f.w.HandoffFixedCandidate(ctx, f.owner, "explicit-both", task.ID, in)
	next := itDecode[domain.Task](t, raw, err)
	if next.MaxRepairs != 1 || next.Repairs != 1 {
		t.Fatal("repair authorization not bounded", next)
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "resume-new-main", next.ID, "resume", domain.VersionRequest{ExpectedVersion: next.Version}); err != nil {
		t.Fatal(err)
	}
	// Main moves again after the approved receipt. Claim must wait instead
	// of silently choosing the newer target or consuming another allowance.
	if err = os.WriteFile(filepath.Join(baseDir, "other2.txt"), []byte("main changed again"), 0600); err != nil {
		t.Fatal(err)
	}
	nextMain, err := f.g.CommitAll(ctx, baseDir, "second main advance", gitops.Identity{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.g.Publish(ctx, baseDir, f.remote, "refs/heads/main", changed, nextMain); err != nil {
		t.Fatal(err)
	}
	req := domain.ClaimRequest{FixedHandoffVersion: domain.FixedHandoffVersion, AssignmentContextVersion: domain.AssignmentContextVersion, Capabilities: recoveryCapabilities("codex")}
	raw, err = f.s.Claim(ctx, target, "drift-claim", req, nextMain.String())
	if err != nil || string(raw) != "null" {
		t.Fatal("main drift caused claim", err, string(raw))
	}
	snap := f.snapshot(t)
	held := snap.Tasks[0]
	h := snap.FixedCandidateHandoffs[0]
	if held.HoldReason != "human_decision" || held.Repairs != next.Repairs {
		t.Fatal("drift changed allowance", held)
	}
	reconfirm := domain.FixedHandoffReconfirmRequest{ExpectedVersion: held.Version, HandoffID: h.ID, ExpectedCurrentMain: nextMain.String(), Reason: "Owner rechecked another main advance"}
	preview, err := f.w.PreviewFixedHandoffReconfirm(ctx, f.owner, held.ID, reconfirm)
	if err != nil || preview.CurrentMain != nextMain.String() || preview.Commit != c.Commit {
		t.Fatal("cannot verify original candidate", preview, err)
	}
	raw, err = f.w.ReconfirmFixedHandoff(ctx, f.owner, "reconfirm", held.ID, reconfirm)
	approved := itDecode[domain.Task](t, raw, err)
	if approved.Repairs != next.Repairs || approved.MaxRepairs != next.MaxRepairs || approved.AuthorizationVersion != next.AuthorizationVersion || len(f.snapshot(t).FixedCandidateHandoffs) != 2 {
		t.Fatal("reconfirmation altered authorization or history", approved)
	}
	replay, err := f.w.ReconfirmFixedHandoff(ctx, f.owner, "reconfirm", held.ID, reconfirm)
	if err != nil || string(replay) != string(raw) {
		t.Fatal("reconfirmation replay", err)
	}
	if _, err = f.s.TaskAction(ctx, f.owner, "resume-reconfirm", approved.ID, "resume", domain.VersionRequest{ExpectedVersion: approved.Version}); err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, target, "claim-new-main", req, nextMain.String())
	a := itDecode[*domain.Assignment](t, raw, err)
	if a == nil || a.Run.Base != c.Commit {
		t.Fatal("new main silently changed initial candidate workspace")
	}
}
