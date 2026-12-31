package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"coordica/internal/domain"
	"coordica/internal/store"
)

type DocumentReviews struct{ Service *Service }

// Each accepted proposal is itself the immutable supplement, with its original
// source, text and decision receipt. This cursor only sequences appends.
func documentVersion(tx *store.Tx, project string) (int64, error) {
	var version int64
	err := tx.Get("document_version", project, &version)
	if errors.Is(err, domain.ErrNotFound) {
		return 0, nil
	}
	return version, err
}

func (d DocumentReviews) Read(ctx context.Context, a Actor) (domain.DocumentProposals, error) {
	var out domain.DocumentProposals
	if err := owner(a); err != nil {
		return out, err
	}
	err := d.Service.DB.View(ctx, func(tx *store.Tx) error {
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		out, err = documentHistory(tx, project.ID)
		if err != nil {
			return err
		}
		shares, err := store.List[domain.DocumentShare](tx, "document_share")
		if err != nil {
			return err
		}
		for _, share := range shares {
			if share.ProjectID == project.ID {
				out.Shares = append(out.Shares, share)
			}
		}
		return nil
	})
	return out, err
}

// A submitted draft becomes reviewable only after the originating evaluation
// succeeds. Failed, cancelled and unfinished attempts cannot supersede an
// earlier proposal. Decisions use this same view inside the write transaction.
func documentHistory(tx *store.Tx, project string) (domain.DocumentProposals, error) {
	var empty domain.DocumentProposals
	version, err := documentVersion(tx, project)
	if err != nil {
		return empty, err
	}
	all, err := store.List[domain.DocumentProposal](tx, "document_proposal")
	if err != nil {
		return empty, err
	}
	slices.Reverse(all)
	seen := make(map[string]bool)
	out := domain.DocumentProposals{ProjectID: project, DocumentVersion: version, Proposals: all[:0]}
	for _, p := range all {
		if p.ProjectID != project || p.Digest != proposalDigest(p) {
			return empty, errDocumentChanged
		}
		if p.State == "pending" {
			var r domain.PlanningRun
			if err := tx.Get("planning_run", p.LeaderRunID, &r); err != nil {
				return empty, err
			}
			if r.State != "succeeded" || !r.Settled || !r.TreeStopped {
				continue
			}
			p.Current = !seen[p.Source.ID] && canAcceptDocument(tx, p, r, version)
		}
		seen[p.Source.ID] = true
		out.Proposals = append(out.Proposals, p)
	}
	return out, nil
}

// A worker lease is only for producing a proposal. The Owner reviews it after
// the original evaluation has completed. No authority survives a changed
// execution baseline, source, goal grant or storage epoch.
func canAcceptDocument(tx *store.Tx, p domain.DocumentProposal, r domain.PlanningRun, version int64) bool {
	if p.State != "pending" || p.Decision != nil || p.BaseDocumentVersion != version {
		return false
	}
	if r.ID != p.LeaderRunID || (!ordinaryDocumentRun(r) && !matchesDocumentOrigin(p, r)) ||
		r.Generation != p.LeaderGeneration ||
		r.Attempt != p.LeaderAttempt || r.AuthorizationVersion != p.AuthorizationVersion ||
		r.DocumentVersion != p.GoalVersion || r.RequirementRevisions[p.Source.ID] != p.Source.ContentRevision ||
		r.BaselineVersion != p.BaselineVersion || r.BaselineDigest != p.BaselineDigest ||
		!documentGoalAllows(tx, r, p.Source.ID) || baselineGate(tx, nil, false) != nil {
		return false
	}
	baseline, err := initialization(tx)
	if err != nil || baseline.ApprovedVersion != p.BaselineVersion || baseline.ApprovedDigest != p.BaselineDigest {
		return false
	}
	_, err = boundInitializationRequirement(tx, &p.Source)
	return err == nil
}

func matchesDocumentOrigin(p domain.DocumentProposal, r domain.PlanningRun) bool {
	return documentRun(r) && r.ProcessID > 0 && p.Source == r.DocumentBinding.Source && p.BaseDocumentVersion == r.DocumentBinding.BaseDocumentVersion
}

func (d DocumentReviews) Decide(ctx context.Context, a Actor, key string, in domain.DocumentProposalDecisionRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if in.ProjectID == "" || !domain.ChatIdentifier.MatchString(in.ProposalID) || len(in.Digest) != 64 ||
		in.ExpectedVersion < 1 || in.Action != "accept" && in.Action != "return" {
		return nil, domain.Fail("invalid_input", "需要精确的文档提案版本与采纳或退回决定")
	}
	check := func(tx *store.Tx) error {
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		if project.ID != in.ProjectID {
			return errDocumentChanged
		}
		return nil
	}
	return mutateRecord(ctx, d.Service, a, key, "document.decide", in, check, func(tx *store.Tx) (any, error) {
		history, err := documentHistory(tx, in.ProjectID)
		if err != nil {
			return nil, err
		}
		index := slices.IndexFunc(history.Proposals, func(p domain.DocumentProposal) bool { return p.ID == in.ProposalID })
		if index < 0 {
			return nil, domain.ErrNotFound
		}
		p := history.Proposals[index]
		if p.Digest != in.Digest || p.Version != in.ExpectedVersion || p.State != "pending" || p.Decision != nil {
			return nil, errDocumentChanged
		}
		decision := domain.DocumentProposalDecision{Action: in.Action, ActorID: a.ID, DecidedAt: d.Service.Now()}
		if in.Action == "accept" {
			if !p.Current {
				return nil, errDocumentChanged
			}
			decision.DocumentVersion = history.DocumentVersion + 1
			if err := tx.Put("document_version", p.ProjectID, decision.DocumentVersion); err != nil {
				return nil, err
			}
			p.State = "accepted"
		} else {
			p.State = "returned"
		}
		p.Current = false
		p.Version++
		p.Decision = &decision
		if err := tx.Put("document_proposal", p.ID, p); err != nil {
			return nil, err
		}
		return p, d.Service.audit(tx, a, "document."+p.State, p.ID, p.Digest)
	})
}
