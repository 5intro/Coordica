package app

import (
	"context"
	"errors"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
)

type unknownCenterMerge struct {
	*testPullHost
	calls int
}

func (h *unknownCenterMerge) Merge(context.Context, domain.PullRequestSpec) (string, error) {
	h.calls++
	return "", errors.New("unknown fixture merge outcome")
}

func TestNodeCenterFinalMergeMemberReviewAndCenterAuthority(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "lost_center_merge_ACK", true: "unknown_without_remote_write"}[unknown], func(t *testing.T) {
			ctx := context.Background()
			f, h := nodeDeliveryFixtureWithMode(t, nil, nil, "node_center_merge")
			local, g := localDelivery(t, f, h)
			if !g.CenterFinalMerge {
				t.Fatal("missing fixed Center merge boundary")
			}
			var receipt nodedelivery.Receipt
			for _, want := range []string{"branch_pending", "pr_pending", "review_wait"} {
				var err error
				receipt, err = local.Advance(ctx, *g)
				if err != nil || receipt.Stage != want {
					t.Fatalf("stage %s: %s %v", want, receipt.Stage, err)
				}
				for i := 0; i < 2; i++ {
					if err = f.s.ReceiveNodeDelivery(ctx, f.node, receipt); err != nil {
						t.Fatal("receipt replay", err)
					}
				}
			}
			if h.ensures != 1 || h.creates != 1 || h.merges != 0 {
				t.Fatal("member did not establish exactly one PR")
			}
			if err := f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: *g, Action: "merge"}); err == nil {
				t.Fatal("member obtained merge permission")
			}
			forged := receipt
			forged.Stage = "merged"
			if err := f.s.ReceiveNodeDelivery(ctx, f.node, forged); err == nil {
				t.Fatal("member merge receipt accepted")
			}
			next, err := f.s.NextNodeDelivery(ctx, f.node)
			if err != nil || next != nil {
				t.Fatal("member received another merge grant", err)
			}
			if err = f.w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			req := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, Capabilities: recoveryCapabilities("claude"), NodeDeliveryRepository: "owner/repo", NodeCenterMergeVersion: domain.NodeCenterMergeVersion}
			base, err := f.w.Base(ctx)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := f.s.Claim(ctx, f.node, ID("author-review"), req, base)
			if err != nil || string(raw) != "null" {
				t.Fatalf("author claimed own review: %s %v", raw, err)
			}
			// Independent peer is a separate registered identity, with no publication credentials.
			rraw, err := f.s.CreatePairing(ctx, f.owner, ID("peer"), "Independent peer")
			pair := itDecode[map[string]string](t, rraw, err)
			reg, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "Independent peer", Platform: "test", Capacity: 1})
			if err != nil {
				t.Fatal(err)
			}
			peer, err := f.s.Authenticate(ctx, reg.Token)
			if err != nil {
				t.Fatal(err)
			}
			req.NodeDeliveryRepository, req.NodeCenterMergeVersion = "", 0
			raw, err = f.s.Claim(ctx, peer, ID("peer-review"), req, base)
			review := itDecode[*domain.Assignment](t, raw, err)
			if review == nil || review.Run.Kind != "review" || review.Run.NodeID != peer.NodeID || review.Run.Base != g.Spec.Head {
				t.Fatalf("distinct peer did not receive fixed review: %+v", review)
			}
			_, err = f.s.Complete(ctx, peer, ID("peer-complete"), review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: ID("peer-session"), Review: testReview(*review, domain.Review{Candidate: g.Spec.Head, Verdict: "approve", Summary: "Independent fixture review", Findings: []string{}})})
			if err != nil {
				t.Fatal(err)
			}
			refreshHosted(t, f)
			if h.merges != 0 {
				t.Fatal("Center merged before remote checks passed")
			}
			h.ci = "success"
			// The worker is permanently stopped at handoff, even with locally ready PR.
			again, err := local.Advance(ctx, *g)
			if err != nil || again.Stage != "review_wait" || h.merges != 0 {
				t.Fatalf("worker left handoff: %s %v", again.Stage, err)
			}
			wrapper := &unknownCenterMerge{testPullHost: h}
			if unknown {
				f.w.PullRequests = wrapper
			} else {
				h.lostMerge = true
			}
			refreshHosted(t, f)
			for i := 0; i < 3; i++ {
				if err = f.w.Tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if unknown {
				if wrapper.calls != 1 || f.candidate(t).State != "reconciling" || h.merges != 0 {
					t.Fatalf("unknown effects replayed: %d %s", wrapper.calls, f.candidate(t).State)
				}
				return
			}
			if h.merges != 1 || h.creates != 1 || f.candidate(t).State != "landed" {
				t.Fatalf("Center did not reconcile exactly one merge: %d %s", h.merges, f.candidate(t).State)
			}
			actual, err := f.g.Query(ctx, f.remote, "refs/heads/main")
			if err != nil || string(actual) != g.Spec.Head {
				t.Fatal("wrong final commit", err)
			}
		})
	}
}

func TestNodeCenterFinalMergeEmbeddedDeveloperUsesCenterPublisher(t *testing.T) {
	ctx := context.Background()
	f, h := nodeDeliveryFixtureWithLocalCenter(t, nil, nil, "node_center_merge", true)
	if len(f.snapshot(t).Nodes) == 0 {
		t.Fatal("missing embedded node")
	}
	if h.creates != 1 || h.merges != 0 {
		t.Fatal("Center owned candidate lacked normal PR")
	}
	// Even the embedded node itself can't receive member publication grants.
	if g, err := f.s.NextNodeDelivery(ctx, f.node); err != nil || g != nil {
		t.Fatal("embedded member grant", err)
	}
	req := domain.ClaimRequest{AssignmentContextVersion: domain.AssignmentContextVersion, ReviewContractVersion: domain.ReviewContractVersion, Capabilities: recoveryCapabilities("claude")}
	base, err := f.w.Base(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := f.s.Claim(ctx, f.node, ID("local-author-review"), req, base)
	if err != nil || string(raw) != "null" {
		t.Fatalf("local author claimed own review: %s %v", raw, err)
	}
	rraw, err := f.s.CreatePairing(ctx, f.owner, ID("peer"), "External independent peer")
	pair := itDecode[map[string]string](t, rraw, err)
	reg, err := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "External independent peer", Platform: "test", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := f.s.Authenticate(ctx, reg.Token)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = f.s.Claim(ctx, peer, ID("peer-review"), req, base)
	review := itDecode[*domain.Assignment](t, raw, err)
	if review == nil || review.Run.Kind != "review" || review.Run.NodeID != peer.NodeID {
		t.Fatalf("missing independent peer claim: %+v", review)
	}
	commit := f.candidate(t).Commit
	_, err = f.s.Complete(ctx, peer, ID("peer-complete"), review.Run.ID, domain.CompleteRequest{Generation: review.Run.Generation, Status: "succeeded", Quiescent: true, SessionID: ID("peer-session"), Review: testReview(*review, domain.Review{Candidate: commit, Verdict: "approve", Summary: "Independent fixture review", Findings: []string{}})})
	if err != nil {
		t.Fatal(err)
	}
	refreshHosted(t, f)
	if h.merges != 0 {
		t.Fatal("pending checks did not gate local developer")
	}
	h.ci = "success"
	h.lostMerge = true
	refreshHosted(t, f)
	if err = f.w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if c := f.candidate(t); c.State != "landed" || h.merges != 1 || h.creates != 1 {
		t.Fatalf("Center failed local delivery: %s merges=%d", c.State, h.merges)
	}
}
