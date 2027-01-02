package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/prreview"
	"coordica/internal/store"
)

const prPrincipalKind = "pr_owner_principal_association"
const prPrincipalHistoryKind = "pr_owner_principal_association_history"

// Owner-only records of advisory numeric viewer associations, never permissions.
type PRPrincipalLedgerRecord struct {
	Binding   prreview.PrincipalBinding `json:"binding"`
	CardID    string                    `json:"card_id"`
	Reason    string                    `json:"reason"`
	LastActor string                    `json:"last_actor"`
	UpdatedAt time.Time                 `json:"updated_at"`
}

type PRPrincipalLedgerStatus struct {
	NodeID                       string                      `json:"node_id"`
	CardID                       string                      `json:"card_id,omitempty"`
	RepositoryID                 int64                       `json:"repository_id"`
	ProjectID                    string                      `json:"project_id"`
	CurrentObservation           *prreview.ViewerObservation `json:"current_observation,omitempty"`
	Existing                     *PRPrincipalLedgerRecord    `json:"existing,omitempty"`
	State                        string                      `json:"state"`
	AuthorRelation               string                      `json:"author_relation"`
	SharedObservedAccount        bool                        `json:"shared_observed_account"`
	IndependentExecutionVerified bool                        `json:"independent_execution_verified"` // deliberately always false
}

type PRPrincipalLedgerRequest struct {
	ExpectedVersion       int64  `json:"expected_version"`
	ExpectedProjectID     string `json:"expected_project_id"`
	ExpectedRepositoryID  int64  `json:"expected_repository_id"`
	ExpectedPolicyVersion int64  `json:"expected_policy_version"`
	ExpectedConfigVersion int64  `json:"expected_config_version"`
	CardID                string `json:"card_id,omitempty"`
	ExpectedReceiptID     string `json:"expected_receipt_id,omitempty"`
	ExpectedAccountID     int64  `json:"expected_account_id,omitempty"`
	LifetimeSeconds       int    `json:"lifetime_seconds,omitempty"`
	Reason                string `json:"reason"`
	Action                string `json:"action"`
}

func principalLedgerID(p domain.Project, cfg domain.PRInspectionConfig, node string) string {
	return Hash(fmt.Sprintf("%s/%d/%s", p.ID, cfg.RepositoryID, node))
}
func principalScope(p domain.Project, cfg domain.PRInspectionConfig, node string) prreview.PrincipalScope {
	return prreview.PrincipalScope{ProjectID: p.ID, RepositoryID: cfg.RepositoryID, ProjectPolicyVersion: p.PolicyVersion, ConfigVersion: cfg.Version, NodeID: node}
}
func readPrincipalLedgerScope(tx *store.Tx) (domain.Project, domain.PRInspectionConfig, error) {
	p, e := getProject(tx)
	if e != nil {
		return p, domain.PRInspectionConfig{}, e
	}
	cfg, e := readPRInspectionConfig(tx, p)
	if e != nil {
		return p, cfg, e
	}
	repo, e := domain.GitHubRepository(p.RepositoryURL)
	if e != nil || !strings.EqualFold(repo, cfg.Repository) || cfg.ProjectID != p.ID || cfg.RepositoryID <= 0 {
		return p, cfg, domain.Fail("conflict", "尚未核实当前项目仓库身份")
	}
	return p, cfg, nil
}
func readPrincipalObservation(tx *store.Tx, p domain.Project, cfg domain.PRInspectionConfig, node, cardID string, now time.Time) (*prreview.ViewerObservation, int64, error) {
	if cardID == "" {
		return nil, 0, nil
	}
	var c domain.PRInspectionCard
	if e := tx.Get(prInspectionCardKind, cardID, &c); e != nil {
		return nil, 0, e
	}
	if c.ProjectID != p.ID || c.Summary.RepositoryID != cfg.RepositoryID || c.ID != prCardID(p.ID, cfg.RepositoryID, c.Summary.Number) || c.Binding == nil || c.Binding.NodeID != node {
		return nil, 0, domain.ErrNotFound
	}
	var n domain.Node
	if e := tx.Get("node", node, &n); errors.Is(e, domain.ErrNotFound) {
		return nil, c.Summary.AuthorID, nil
	} else if e != nil {
		return nil, 0, e
	}
	if n.ID != node || n.Revoked || n.DisabledNewWork || n.Draining || p.Paused || !cfg.Enabled || cfg.FailureCode != "" || c.EvidenceFailure != "" {
		return nil, c.Summary.AuthorID, nil
	}
	g, st, e := currentPRNodePatrolGrant(tx, p, cfg, c, n)
	if e != nil {
		return nil, 0, e
	}
	if st.LastSuccessReceiptID == "" {
		return nil, c.Summary.AuthorID, nil
	}
	var rec PRNodePatrolRecord
	if e = tx.Get(prNodePatrolReceiptKind, st.LastSuccessReceiptID, &rec); e != nil {
		return nil, 0, e
	}
	if rec.NodeID != node || rec.CardID != cardID || rec.ReceivedAt.IsZero() || now.Before(rec.ReceivedAt) || st.LastSuccess == nil || !st.LastSuccess.Equal(rec.ReceivedAt) || !currentPRViewer(rec, g, st, now) {
		return nil, c.Summary.AuthorID, nil
	}
	return &prreview.ViewerObservation{Scope: principalScope(p, cfg, node), AccountID: rec.Receipt.Observation.ViewerAccountID, ReceiptID: rec.Receipt.Grant.ID, ObservedAt: rec.ReceivedAt, ValidUntil: st.NextCheck, Current: true}, c.Summary.AuthorID, nil
}
func (w *PRInspection) principalLedgerStatus(tx *store.Tx, p domain.Project, cfg domain.PRInspectionConfig, node, card string) (PRPrincipalLedgerStatus, error) {
	out := PRPrincipalLedgerStatus{ProjectID: p.ID, RepositoryID: cfg.RepositoryID, NodeID: node, CardID: card, State: "unknown_current_observation", AuthorRelation: "unknown"}
	if !domain.ChatIdentifier.MatchString(node) {
		return out, domain.Fail("invalid_input", "主机标识不正确")
	}
	var old PRPrincipalLedgerRecord
	if e := tx.Get(prPrincipalKind, principalLedgerID(p, cfg, node), &old); e == nil {
		out.Existing = &old
		if card == "" {
			card = old.CardID
			out.CardID = card
		}
	} else if !errors.Is(e, domain.ErrNotFound) {
		return out, e
	}
	obs, author, e := readPrincipalObservation(tx, p, cfg, node, card, w.Service.Now())
	if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return out, e
	}
	if e != nil {
		return out, nil
	}
	if obs == nil {
		return out, nil
	}
	out.CurrentObservation = obs
	var binding *prreview.PrincipalBinding
	if out.Existing != nil {
		binding = &out.Existing.Binding
	}
	st := prreview.EvaluatePrincipalBinding(principalScope(p, cfg, node), binding, *obs, w.Service.Now())
	out.State = st.State
	out.AuthorRelation = domain.PRViewerRelation(obs.AccountID, author)
	out.SharedObservedAccount = out.AuthorRelation == "same_account"
	// Only current, same-scope accepted observations on existing bound cards
	// are compared. This does not claim full account coverage.
	records, e := store.List[PRPrincipalLedgerRecord](tx, prPrincipalKind)
	if e != nil {
		return out, e
	}
	for _, other := range records {
		scope := other.Binding.Scope
		if scope.ProjectID != p.ID || scope.RepositoryID != cfg.RepositoryID || scope.NodeID == node {
			continue
		}
		ob, _, err := readPrincipalObservation(tx, p, cfg, scope.NodeID, other.CardID, w.Service.Now())
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return out, err
		}
		if ob != nil && ob.AccountID == obs.AccountID {
			out.SharedObservedAccount = true
			break
		}
	}
	return out, nil
}
func (w *PRInspection) PrincipalLedgerStatus(ctx context.Context, a Actor, node, card string) (out PRPrincipalLedgerStatus, err error) {
	if err = owner(a); err != nil {
		return
	}
	err = w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, cfg, e := readPrincipalLedgerScope(tx)
		if e != nil {
			return e
		}
		out, e = w.principalLedgerStatus(tx, p, cfg, node, card)
		return e
	})
	return
}
func (w *PRInspection) ChangePrincipalLedger(ctx context.Context, a Actor, key, node string, in PRPrincipalLedgerRequest) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	if !domain.ChatIdentifier.MatchString(node) || !reasonValid(in.Reason) || in.ExpectedVersion < 0 || in.Action != "confirm" && in.Action != "revoke" {
		return nil, domain.Fail("invalid_input", "需要有效主机、版本及确认或撤销原因")
	}
	check := func(tx *store.Tx) error {
		p, cfg, e := readPrincipalLedgerScope(tx)
		if e != nil {
			return e
		}
		if p.ID != in.ExpectedProjectID || cfg.RepositoryID != in.ExpectedRepositoryID || p.PolicyVersion != in.ExpectedPolicyVersion || cfg.Version != in.ExpectedConfigVersion {
			return domain.Fail("conflict", "项目仓库或授权配置版本已变化")
		}
		return nil
	}
	return mutateRecord(ctx, w.Service, a, key, "pr_inspection.principal."+node, in, check, func(tx *store.Tx) (any, error) {
		p, cfg, e := readPrincipalLedgerScope(tx)
		if e != nil {
			return nil, e
		}
		if p.ID != in.ExpectedProjectID || cfg.RepositoryID != in.ExpectedRepositoryID || p.PolicyVersion != in.ExpectedPolicyVersion || cfg.Version != in.ExpectedConfigVersion {
			return nil, domain.Fail("conflict", "项目仓库或授权配置版本已变化")
		}
		id := principalLedgerID(p, cfg, node)
		var prior PRPrincipalLedgerRecord
		if e = tx.Get(prPrincipalKind, id, &prior); e != nil && !errors.Is(e, domain.ErrNotFound) {
			return nil, e
		}
		if prior.Binding.Version != in.ExpectedVersion {
			return nil, domain.Fail("conflict", "账号关联版本已变化")
		}
		now := w.Service.Now()
		reason := reviewText(in.Reason, 1000)
		if reason == "" {
			return nil, domain.Fail("invalid_input", "确认或撤销原因无效")
		}
		var rec PRPrincipalLedgerRecord
		if in.Action == "revoke" {
			if prior.Binding.Version <= 0 || prior.Binding.Revoked || in.CardID != "" || in.ExpectedReceiptID != "" || in.ExpectedAccountID != 0 || in.LifetimeSeconds != 0 {
				return nil, domain.Fail("conflict", "仅可撤销现有有效账号关联记录")
			}
			rec = prior
			rec.Binding.Revoked = true
			rec.Binding.Version++
		} else {
			if in.LifetimeSeconds < 60 || in.LifetimeSeconds > 86400 || in.CardID == "" || in.ExpectedReceiptID == "" || in.ExpectedAccountID <= 0 {
				return nil, domain.Fail("invalid_input", "确认需指定当前观察记录、正数账号与 60 至 86400 秒有效期")
			}
			obs, _, err := readPrincipalObservation(tx, p, cfg, node, in.CardID, now)
			if err != nil {
				return nil, err
			}
			if obs == nil || obs.ReceiptID != in.ExpectedReceiptID || obs.AccountID != in.ExpectedAccountID {
				return nil, domain.Fail("conflict", "当前账号观察缺失或已变化；请重新核对")
			}
			rec = PRPrincipalLedgerRecord{CardID: in.CardID, Binding: prreview.PrincipalBinding{Scope: obs.Scope, AccountID: obs.AccountID, Version: prior.Binding.Version + 1, OwnerActorID: a.ID, ConfirmedReceiptID: obs.ReceiptID, ConfirmedObservationAt: obs.ObservedAt, ConfirmedAt: now, ExpiresAt: now.Add(time.Duration(in.LifetimeSeconds) * time.Second)}}
			if st := prreview.EvaluatePrincipalBinding(obs.Scope, &rec.Binding, *obs, now); st.State != "owner_binding_matches_observation" {
				return nil, domain.Fail("conflict", "观察和确认记录不一致")
			}
		}
		rec.Reason, rec.LastActor, rec.UpdatedAt = reason, a.ID, now
		if e = tx.Put(prPrincipalHistoryKind, fmt.Sprintf("%s_%d", id, rec.Binding.Version), rec); e != nil {
			return nil, e
		}
		if e = tx.Put(prPrincipalKind, id, rec); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.principal_"+in.Action, node, "Owner changed advisory numeric account association; no execution or approval authority"); e != nil {
			return nil, e
		}
		return rec, nil
	})
}
