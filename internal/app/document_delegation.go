package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Only a Center-owned, in-process executor can consume this one-shot callback.
// There is no public submission route, tool selection, chat role or recoverable
// bearer credential. Dedicated native instructions are handled at settlement.
type documentDelegationKey struct{}
type documentDelegation func(string, int64, func([]byte) (documentDraft, error)) error

type documentDraft struct {
	InputDigest, Title, Body, Reason, Impact string
}

var errDocumentChanged = domain.Fail("version_conflict", "约定、需求来源或文档版本已变化，请重新核对提案")

func ordinaryDocumentRun(r domain.PlanningRun) bool {
	return r.ID != "" && r.DocumentBinding == nil && r.Purpose == "" && r.ScopeRequestID == "" && r.RequirementChangeID == "" &&
		r.FailureAssessmentID == "" && r.Generation > 0 && r.Attempt >= 0
}

func documentGoalAllows(tx *store.Tx, r domain.PlanningRun, id string) bool {
	d, err := goalDocument(tx)
	return err == nil && d.Status == "admitted" && d.Version == r.DocumentVersion &&
		d.AuthorizationVersion == r.AuthorizationVersion && d.ApprovedVersion == d.Version &&
		d.ApprovedAuthorizationVersion == d.AuthorizationVersion && d.AdmittedDocumentVersion == d.Version &&
		d.AdmittedAuthorizationVersion == d.AuthorizationVersion && len(documentMissing(d)) == 0 &&
		goalAllowsRequirement(tx, d, id)
}

func withDocumentDelegation(ctx context.Context, s *Service, r domain.PlanningRun) context.Context {
	if !ordinaryDocumentRun(r) {
		return ctx
	}
	var used atomic.Bool
	submit := documentDelegation(func(id string, revision int64, format func([]byte) (documentDraft, error)) error {
		if format == nil || !used.CompareAndSwap(false, true) {
			return errDocumentChanged
		}
		var proposal domain.DocumentProposal
		var payload []byte
		err := s.DB.View(ctx, func(tx *store.Tx) error {
			var err error
			proposal, payload, err = documentMaterial(tx, r, id, revision, s.Now())
			return err
		})
		if err != nil {
			return err
		}
		// Do not pass a Center context, project directory or any other source.
		digest := Hash(string(payload))
		draft, err := format(payload)
		if err != nil {
			return err
		}
		if draft.InputDigest != digest || !draft.valid() {
			return domain.Fail("invalid_input", "文档提案内容或输入摘要无效")
		}
		return s.DB.Update(ctx, func(tx *store.Tx) error {
			current, input, err := documentMaterial(tx, r, id, revision, s.Now())
			if err != nil {
				return err
			}
			if current != proposal || Hash(string(input)) != digest {
				return errDocumentChanged
			}
			return s.saveDocumentDraft(tx, proposal, draft)
		})
	})
	return context.WithValue(ctx, documentDelegationKey{}, submit)
}

func (s *Service) saveDocumentDraft(tx *store.Tx, proposal domain.DocumentProposal, draft documentDraft) error {
	proposal.Title, proposal.Body = draft.Title, draft.Body
	proposal.Reason, proposal.Impact = draft.Reason, draft.Impact
	proposal.CreatedAt = s.Now()
	proposal.Digest = proposalDigest(proposal)
	if err := tx.Put("document_proposal", proposal.ID, proposal); err != nil {
		return err
	}
	return s.audit(tx, Actor{ID: "center"}, "document.proposed", proposal.ID, proposal.Digest)
}

func (d documentDraft) valid() bool {
	for _, value := range []string{d.Title, d.Body, d.Reason, d.Impact} {
		if strings.TrimSpace(value) == "" || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return false
		}
	}
	return len(d.Title) <= 512 && len(d.Body) <= 64<<10 && len(d.Reason) <= 4096 && len(d.Impact) <= 4096
}

func documentMaterial(tx *store.Tx, r domain.PlanningRun, id string, revision int64, now time.Time) (domain.DocumentProposal, []byte, error) {
	var p domain.DocumentProposal
	var live domain.PlanningRun
	if err := tx.Get("planning_run", r.ID, &live); err != nil {
		return p, nil, err
	}
	if documentRun(live) {
		if documentGrant(live) != documentGrant(r) || live.GrantSeconds <= 0 || !documentRun(r) || live.DocumentBinding.Source.ID != id {
			return p, nil, errDocumentChanged
		}
		if err := documentAuthority(tx, live); err != nil {
			return p, nil, err
		}
	} else if !ordinaryDocumentRun(live) {
		return p, nil, errDocumentChanged
	}
	if live.ID != r.ID || live.Attempt != r.Attempt || live.Settled ||
		live.TreeStopped || !now.Before(live.Deadline) || !now.Before(live.LeaseUntil) ||
		revision < 1 || r.RequirementRevisions[id] != revision || live.RequirementRevisions[id] != revision ||
		!documentGoalAllows(tx, live, id) || live.BaselineVersion != r.BaselineVersion || live.BaselineDigest != r.BaselineDigest {
		return p, nil, errDocumentChanged
	}
	if _, err := currentLeaderBaseline(tx, r); err != nil {
		return p, nil, err
	}
	project, err := getProject(tx)
	if err != nil {
		return p, nil, err
	}
	epoch, err := store.CoordinationEpoch(tx)
	if err != nil {
		return p, nil, err
	}
	source, err := activeInitializationRequirement(tx, id, revision)
	if err != nil {
		return p, nil, err
	}
	version, err := documentVersion(tx, project.ID)
	if err != nil {
		return p, nil, err
	}
	p = domain.DocumentProposal{
		ID: "doc_" + Hash(r.ID), Version: 1, State: "pending", ProjectID: project.ID,
		LeaderRunID: r.ID, LeaderGeneration: r.Generation, LeaderAttempt: r.Attempt,
		GoalVersion: r.DocumentVersion, AuthorizationVersion: r.AuthorizationVersion,
		BaselineVersion: r.BaselineVersion, BaselineDigest: r.BaselineDigest, BaseDocumentVersion: version,
		Source: domain.InitializationRequirementSource{ID: id, ContentRevision: revision,
			ContentDigest: initializationRequirementDigest(source), ScopeDigest: initializationSourceScope(project.ID, epoch)},
	}
	if live.DocumentBinding != nil && (p.Source != live.DocumentBinding.Source || version != live.DocumentBinding.BaseDocumentVersion) {
		return p, nil, errDocumentChanged
	}
	var existing domain.DocumentProposal
	if err := tx.Get("document_proposal", p.ID, &existing); !errors.Is(err, domain.ErrNotFound) {
		if err != nil {
			return p, nil, err
		}
		return p, nil, errDocumentChanged
	}
	payload, err := serializeDocsRequirement(tx, project.ID, p.Source)
	return p, payload, err
}

func proposalDigest(p domain.DocumentProposal) string {
	p.Digest, p.Version, p.State, p.Current, p.Decision = "", 1, "pending", false, nil
	body, _ := json.Marshal(p)
	return Hash(string(body))
}
