package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const prInternalHumanReviewKind = "pr_internal_human_review"
const prInternalHumanReviewEventKind = "pr_internal_human_review_event"

// An internal Owner opinion only. This is neither an independent execution
// receipt nor a GitHub review and it is not consumed by any execution gate.
type PRInternalHumanReviewEvent struct {
	ID              string    `json:"id"`
	CardID          string    `json:"card_id"`
	CardVersion     int64     `json:"card_version"`
	ProjectID       string    `json:"project_id"`
	RepositoryID    int64     `json:"repository_id"`
	Number          int       `json:"number"`
	PolicyVersion   int64     `json:"policy_version"`
	ConfigVersion   int64     `json:"config_version"`
	Head            string    `json:"head"`
	Base            string    `json:"base"`
	Version         int64     `json:"version"`
	PreviousVersion int64     `json:"previous_version"`
	Actor           string    `json:"actor"`
	Kind            string    `json:"kind"`
	Note            string    `json:"note"`
	CreatedAt       time.Time `json:"created_at"`
	Source          string    `json:"source"`
}
type prInternalHumanReviewIndex struct {
	LastEvent PRInternalHumanReviewEvent  `json:"last_event"`
	Decision  *PRInternalHumanReviewEvent `json:"decision,omitempty"`
}
type PRInternalHumanReviewInput struct {
	ExpectedCardVersion int64  `json:"expected_card_version"`
	ExpectedVersion     int64  `json:"expected_version"`
	ProjectID           string `json:"project_id"`
	RepositoryID        int64  `json:"repository_id"`
	PolicyVersion       int64  `json:"policy_version"`
	ConfigVersion       int64  `json:"config_version"`
	Head                string `json:"head"`
	Base                string `json:"base"`
	Kind                string `json:"kind"`
	Note                string `json:"note"`
}
type PRInternalHumanReviewStatus struct {
	CardID                       string                       `json:"card_id"`
	CardVersion                  int64                        `json:"card_version"`
	Version                      int64                        `json:"version"`
	ProjectID                    string                       `json:"project_id"`
	RepositoryID                 int64                        `json:"repository_id"`
	PolicyVersion                int64                        `json:"policy_version"`
	ConfigVersion                int64                        `json:"config_version"`
	Head                         string                       `json:"head"`
	Base                         string                       `json:"base"`
	RecordAvailable              bool                         `json:"record_available"`
	CurrentDecision              *PRInternalHumanReviewEvent  `json:"current_decision,omitempty"`
	PreviousDecision             *PRInternalHumanReviewEvent  `json:"previous_decision,omitempty"`
	Events                       []PRInternalHumanReviewEvent `json:"events"`
	Next                         int64                        `json:"next,omitempty"`
	FormalGitHubApproval         bool                         `json:"formal_github_approval"`         // deliberately false
	IndependentExecutionVerified bool                         `json:"independent_execution_verified"` // deliberately false
	State                        string                       `json:"state"`
}

func readPRInternalHumanReviewIndex(tx *store.Tx, id string) (prInternalHumanReviewIndex, error) {
	var index prInternalHumanReviewIndex
	e := tx.Get(prInternalHumanReviewKind, id, &index)
	if errors.Is(e, domain.ErrNotFound) {
		e = nil
	}
	return index, e
}
func prInternalHumanReviewCurrent(p domain.Project, cfg domain.PRInspectionConfig, c domain.PRInspectionCard, event PRInternalHumanReviewEvent) bool {
	return event.Source == "internal_owner_opinion" && event.CardID == c.ID && event.CardVersion == c.Version && event.ProjectID == p.ID && event.RepositoryID == cfg.RepositoryID && event.Number == c.Summary.Number && event.PolicyVersion == p.PolicyVersion && event.ConfigVersion == cfg.Version && event.Head == c.Summary.Head && event.Base == c.Summary.Base
}
func prInternalHumanReviewAvailable(p domain.Project, cfg domain.PRInspectionConfig, c domain.PRInspectionCard, now time.Time) bool {
	return prReviewObservationCurrent(p, cfg, c, now) && c.Summary.State == "open" && !c.Summary.Draft && c.ID == prCardID(p.ID, cfg.RepositoryID, c.Summary.Number)
}
func (w *PRInspection) InternalHumanReviewStatus(ctx context.Context, a Actor, id string, before int64) (out PRInternalHumanReviewStatus, err error) {
	if err = owner(a); err != nil {
		return
	}
	err = w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, cfg, c, e := readPRReviewCard(tx, id)
		if e != nil {
			return e
		}
		idx, e := readPRInternalHumanReviewIndex(tx, id)
		if e != nil {
			return e
		}
		out = PRInternalHumanReviewStatus{CardID: id, CardVersion: c.Version, Version: idx.LastEvent.Version, ProjectID: p.ID, RepositoryID: cfg.RepositoryID, PolicyVersion: p.PolicyVersion, ConfigVersion: cfg.Version, Head: c.Summary.Head, Base: c.Summary.Base, RecordAvailable: prInternalHumanReviewAvailable(p, cfg, c, w.Service.Now()), State: "no_current_internal_opinion"}
		if !out.RecordAvailable {
			out.State = "current_observation_unavailable"
		}
		if idx.Decision != nil {
			if out.RecordAvailable && prInternalHumanReviewCurrent(p, cfg, c, *idx.Decision) {
				out.CurrentDecision = idx.Decision
				out.State = "internal_opinion_only"
			} else {
				out.PreviousDecision = idx.Decision
				if out.RecordAvailable {
					out.State = "previous_opinion_stale"
				}
			}
		}
		out.Events, out.Next, e = store.PRInspectionHistoryPage[PRInternalHumanReviewEvent](tx, prInternalHumanReviewEventKind, id, before, 20)
		return e
	})
	return
}
func (w *PRInspection) RecordInternalHumanReview(ctx context.Context, a Actor, key, id string, in PRInternalHumanReviewInput) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	if in.ExpectedCardVersion < 1 || in.ExpectedVersion < 0 || !reasonValid(in.Note) || a.ID == "" {
		return nil, domain.Fail("invalid_input", "记录内部意见需要明确版本和说明")
	}
	switch in.Kind {
	case "comment", "approve", "changes_requested", "blocked":
	default:
		return nil, domain.Fail("invalid_input", "内部审查类型不受支持")
	}
	note := strings.TrimSpace(reviewText(in.Note, 1000))
	if note == "" {
		return nil, domain.Fail("invalid_input", "内部意见说明不能为空")
	}
	check := func(tx *store.Tx) error {
		p, cfg, c, e := readPRReviewCard(tx, id)
		if e != nil {
			return e
		}
		if !prInternalHumanReviewAvailable(p, cfg, c, w.Service.Now()) || c.Version != in.ExpectedCardVersion || p.ID != in.ProjectID || cfg.RepositoryID != in.RepositoryID || p.PolicyVersion != in.PolicyVersion || cfg.Version != in.ConfigVersion || c.Summary.Head != in.Head || c.Summary.Base != in.Base {
			return domain.Fail("conflict", "PR、提交、基线或项目授权已变化；请刷新当前审查材料")
		}
		return nil
	}
	return mutateRecord(ctx, w.Service, a, key, "pr_inspection.internal_human_review."+id, in, check, func(tx *store.Tx) (any, error) {
		p, cfg, c, e := readPRReviewCard(tx, id)
		if e != nil {
			return nil, e
		}
		idx, e := readPRInternalHumanReviewIndex(tx, id)
		if e != nil {
			return nil, e
		}
		if idx.LastEvent.Version != in.ExpectedVersion {
			prior := idx.LastEvent
			if prior.Version > 0 && prior.PreviousVersion == in.ExpectedVersion && prior.Actor == a.ID && prior.Kind == in.Kind && prior.Note == note && prInternalHumanReviewCurrent(p, cfg, c, prior) {
				return prior, nil
			}
			return nil, domain.Fail("version_conflict", "内部审查记录已变化，请刷新")
		}
		// Same decision text/action on the same comparison and latest version is
		// a repeat, not another review event. Editing requires a distinct opinion.
		if prior := idx.LastEvent; prior.Version > 0 && prior.Actor == a.ID && prior.Kind == in.Kind && prior.Note == note && prInternalHumanReviewCurrent(p, cfg, c, prior) {
			return prior, nil
		}
		rec := PRInternalHumanReviewEvent{ID: "prhumanreview_" + Hash(fmt.Sprintf("%s/%d", id, idx.LastEvent.Version+1)), CardID: id, CardVersion: c.Version, ProjectID: p.ID, RepositoryID: cfg.RepositoryID, Number: c.Summary.Number, PolicyVersion: p.PolicyVersion, ConfigVersion: cfg.Version, Head: in.Head, Base: in.Base, Version: idx.LastEvent.Version + 1, PreviousVersion: idx.LastEvent.Version, Actor: a.ID, Kind: in.Kind, Note: note, CreatedAt: w.Service.Now(), Source: "internal_owner_opinion"}
		idx.LastEvent = rec
		if rec.Kind != "comment" {
			idx.Decision = &rec
		}
		if e = tx.Put(prInternalHumanReviewEventKind, rec.ID, rec); e != nil {
			return nil, e
		}
		if e = tx.Put(prInternalHumanReviewKind, id, idx); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.internal_human_review", id, "Internal human opinion recorded; not a GitHub approval, task authorization or publication decision"); e != nil {
			return nil, e
		}
		return rec, nil
	})
}
