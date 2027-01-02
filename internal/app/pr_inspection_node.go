package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const prNodePatrolStateKind = "pr_node_patrol_state"
const prNodePatrolReceiptKind = "pr_node_patrol_receipt"

type prNodePatrolState struct {
	CardID               string     `json:"card_id"`
	NodeID               string     `json:"node_id"`
	CardVersion          int64      `json:"card_version"`
	ConfigVersion        int64      `json:"config_version"`
	Attempt              int64      `json:"attempt"`
	LastAttempt          time.Time  `json:"last_attempt"`
	LastSuccess          *time.Time `json:"last_success,omitempty"`
	LastSuccessReceiptID string     `json:"last_success_receipt_id,omitempty"`
	NextCheck            time.Time  `json:"next_check"`
	FailureCode          string     `json:"failure_code,omitempty"`
	Failures             int        `json:"failures"`
}
type PRNodePatrolRecord struct {
	CardID     string                         `json:"card_id"`
	NodeID     string                         `json:"node_id"`
	Source     string                         `json:"source"`
	ReceivedAt time.Time                      `json:"received_at"`
	Receipt    domain.PRInspectionNodeReceipt `json:"receipt"`
	// Compare only the observed account against PR author; never review authority.
	ViewerAuthorRelation string `json:"viewer_author_relation,omitempty"`
	ViewerCurrent        bool   `json:"viewer_current,omitempty"`
}
type PRNodePatrolHistory struct {
	Records []PRNodePatrolRecord `json:"records"`
	Next    int64                `json:"next,omitempty"`
}

func prNodeStateID(card, node string) string { return Hash(card + "/" + node) }
func prNodePatrolStateFor(tx *store.Tx, c domain.PRInspectionCard, cfg domain.PRInspectionConfig, n domain.Node) (prNodePatrolState, error) {
	var st prNodePatrolState
	e := tx.Get(prNodePatrolStateKind, prNodeStateID(c.ID, n.ID), &st)
	if errors.Is(e, domain.ErrNotFound) {
		e = nil
	}
	if e != nil {
		return st, e
	}
	// Backoff survives card/config edits: do not send a new read earlier
	// just because a provider returned a new head or Owner edits settings.
	return st, nil
}
func currentPRNodePatrolGrant(tx *store.Tx, p domain.Project, cfg domain.PRInspectionConfig, c domain.PRInspectionCard, n domain.Node) (*domain.PRInspectionNodeGrant, prNodePatrolState, error) {
	var st prNodePatrolState
	if c.Binding == nil || c.Binding.NodeID != n.ID || c.ProjectID != p.ID || c.Summary.RepositoryID != cfg.RepositoryID || cfg.RepositoryID <= 0 || c.ID != prCardID(p.ID, cfg.RepositoryID, c.Summary.Number) {
		return nil, st, nil
	}
	repo, e := domain.GitHubRepository(p.RepositoryURL)
	if e != nil || !strings.EqualFold(repo, cfg.Repository) {
		return nil, st, nil
	}
	g := domain.PRInspectionNodeGrant{ProjectID: p.ID, ProjectPolicyVersion: p.PolicyVersion, ConfigVersion: cfg.Version, CardID: c.ID, CardVersion: c.Version, NodeID: n.ID, TaskID: c.Binding.TaskID, Repository: cfg.Repository, RepositoryID: cfg.RepositoryID, Number: c.Summary.Number, Head: c.Summary.Head, Base: c.Summary.Base}
	if g.TaskID != "" {
		var task domain.Task
		if e = tx.Get("task", g.TaskID, &task); e != nil {
			if errors.Is(e, domain.ErrNotFound) {
				return nil, st, nil
			}
			return nil, st, e
		}
		bound, e := developmentNode(tx, task)
		if e != nil {
			return nil, st, e
		}
		if bound != n.ID {
			return nil, st, nil
		}
		g.TaskAuthorizationVersion = task.AuthorizationVersion
	}
	st, e = prNodePatrolStateFor(tx, c, cfg, n)
	if e != nil {
		return nil, st, e
	}
	if st.Attempt < 0 || st.Attempt == int64(^uint64(0)>>1) {
		return nil, st, domain.Fail("conflict", "巡检次数证据异常")
	}
	g.Attempt = st.Attempt + 1
	g.ID = g.Key()
	if !g.Valid() {
		return nil, st, domain.Fail("conflict", "巡检固定版本无效")
	}
	return &g, st, nil
}
func (w *PRInspection) NodePatrolAdvertised(ctx context.Context, a Actor) bool {
	enabled := false
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		n, e := nodeConsoleActor(tx, a)
		if e != nil {
			return e
		}
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		enabled = cfg.Enabled && !p.Paused && !n.Draining && !n.DisabledNewWork
		return nil
	})
	return e == nil && enabled
}

// Read-only due grant; no execution slot or permission created.
func (w *PRInspection) NextNodePatrol(ctx context.Context, a Actor) (*domain.PRInspectionNodeGrant, error) {
	var out *domain.PRInspectionNodeGrant
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		n, e := nodeConsoleActor(tx, a)
		if e != nil {
			return e
		}
		p, e := getProject(tx)
		if errors.Is(e, domain.ErrNotFound) {
			return nil
		}
		if e != nil {
			return e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		if p.Paused || !cfg.Enabled || n.Draining || n.DisabledNewWork {
			return nil
		}
		cards, e := store.List[domain.PRInspectionCard](tx, prInspectionCardKind)
		if e != nil {
			return e
		}
		type due struct {
			g  *domain.PRInspectionNodeGrant
			st prNodePatrolState
		}
		list := []due{}
		for _, c := range cards {
			g, st, e := currentPRNodePatrolGrant(tx, p, cfg, c, n)
			if e != nil {
				return e
			}
			if g != nil && !w.Service.Now().Before(st.NextCheck) {
				list = append(list, due{g, st})
			}
		}
		sort.Slice(list, func(i, j int) bool {
			if !list[i].st.NextCheck.Equal(list[j].st.NextCheck) {
				return list[i].st.NextCheck.Before(list[j].st.NextCheck)
			}
			return list[i].g.CardID < list[j].g.CardID
		})
		if len(list) > 0 {
			out = list[0].g
		}
		return nil
	})
	return out, e
}

// This receipt is separate advisory metadata. It can never mutate Center
// authoritative card/round, task, candidate, Run or publication proof.
func (w *PRInspection) ReceiveNodePatrol(ctx context.Context, a Actor, key string, in domain.PRInspectionNodeReceipt) (json.RawMessage, error) {
	if a.Role != "node" || a.NodeID != in.Grant.NodeID {
		return nil, domain.Fail("forbidden", "巡检回执仅属于原认证节点")
	}
	if !in.Valid() || key != in.Grant.ID {
		return nil, domain.Fail("invalid_input", "巡检回执与固定授权键不符")
	}
	check := func(tx *store.Tx) error { _, e := nodeConsoleActor(tx, a); return e }
	return mutateRecord(ctx, w.Service, a, key, "pr_inspection.node_receipt", in, check, func(tx *store.Tx) (any, error) {
		n, e := nodeConsoleActor(tx, a)
		if e != nil {
			return nil, e
		}
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return nil, e
		}
		if p.Paused || n.Draining || n.DisabledNewWork {
			return nil, domain.Fail("patrol_paused", "巡检暂停；保留未确认回执")
		}
		if !cfg.Enabled || in.Grant.ProjectID != p.ID || cfg.Version != in.Grant.ConfigVersion {
			return nil, domain.Fail("patrol_stale", "巡检设置已变化；保留旧回执")
		}
		var c domain.PRInspectionCard
		if e = tx.Get(prInspectionCardKind, in.Grant.CardID, &c); e != nil {
			if errors.Is(e, domain.ErrNotFound) {
				return nil, domain.Fail("patrol_stale", "原巡检卡不存在")
			}
			return nil, e
		}
		g, st, e := currentPRNodePatrolGrant(tx, p, cfg, c, n)
		if e != nil {
			return nil, e
		}
		if g == nil || *g != in.Grant {
			return nil, domain.Fail("patrol_stale", "原节点归属、仓库、提交或授权版本已变化")
		}
		if w.Service.Now().Before(st.NextCheck) {
			return nil, domain.Fail("patrol_stale", "该巡检轮次尚未授权")
		}
		now := w.Service.Now()
		st.CardID, st.NodeID, st.CardVersion, st.ConfigVersion, st.Attempt = c.ID, n.ID, c.Version, cfg.Version, g.Attempt
		st.LastAttempt = now
		st.FailureCode = in.FailureCode
		interval := time.Duration(cfg.IntervalSeconds) * time.Second
		if in.FailureCode == "" {
			st.LastSuccess = &now
			st.LastSuccessReceiptID = g.ID
			st.Failures = 0
		} else {
			st.Failures = min(st.Failures+1, 8)
			interval = min(interval*time.Duration(1<<st.Failures), time.Hour)
		}
		st.NextCheck = now.Add(interval)
		record := PRNodePatrolRecord{CardID: c.ID, NodeID: n.ID, Source: "runner_advisory", ReceivedAt: now, Receipt: in, ViewerAuthorRelation: "unknown"}
		if in.Observation != nil {
			record.ViewerAuthorRelation = domain.PRViewerRelation(in.Observation.ViewerAccountID, c.Summary.AuthorID)
		}
		if e = tx.Put(prNodePatrolReceiptKind, g.ID, record); e != nil {
			return nil, e
		}
		if e = tx.Put(prNodePatrolStateKind, prNodeStateID(c.ID, n.ID), st); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.node_observed", c.ID, fmt.Sprintf("advisory PR observation attempt %d", g.Attempt)); e != nil {
			return nil, e
		}
		return domain.PRInspectionNodeAck{ID: g.ID, Recorded: true}, nil
	})
}

// Only the most recently acknowledged observation for the same current scope
// may be shown as current advisory metadata. An old receipt remains history.
func currentPRViewer(record PRNodePatrolRecord, g *domain.PRInspectionNodeGrant, st prNodePatrolState, now time.Time) bool {
	if g == nil || record.Source != "runner_advisory" || !record.Receipt.Valid() || record.Receipt.Observation == nil || record.Receipt.Observation.ViewerAccountID <= 0 || st.FailureCode != "" || st.LastSuccessReceiptID != record.Receipt.Grant.ID || !now.Before(st.NextCheck) {
		return false
	}
	current := *g
	current.Attempt = record.Receipt.Grant.Attempt
	current.ID = current.Key()
	return current == record.Receipt.Grant
}

func (w *PRInspection) NodePatrolHistory(ctx context.Context, a Actor, id string, before int64) (PRNodePatrolHistory, error) {
	out := PRNodePatrolHistory{Records: []PRNodePatrolRecord{}}
	if e := owner(a); e != nil {
		return out, e
	}
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		var c domain.PRInspectionCard
		if e = tx.Get(prInspectionCardKind, id, &c); e != nil {
			return e
		}
		if c.ProjectID != p.ID || c.Summary.RepositoryID != cfg.RepositoryID {
			return domain.ErrNotFound
		}
		out.Records, out.Next, e = store.PRInspectionHistoryPage[PRNodePatrolRecord](tx, prNodePatrolReceiptKind, id, before, 20)
		if e != nil {
			return e
		}
		// This is a read-side flag, never persisted or used for authorization.
		if cfg.Enabled && !p.Paused && c.Binding != nil {
			var n domain.Node
			e = tx.Get("node", c.Binding.NodeID, &n)
			if errors.Is(e, domain.ErrNotFound) {
				return nil
			}
			if e != nil {
				return e
			}
			if n.Revoked || n.DisabledNewWork || n.Draining {
				return nil
			}
			g, st, e := currentPRNodePatrolGrant(tx, p, cfg, c, n)
			if e != nil {
				return e
			}
			for i := range out.Records {
				out.Records[i].ViewerCurrent = currentPRViewer(out.Records[i], g, st, w.Service.Now())
			}
		}
		return nil
	})
	return out, e
}
func (w *PRInspection) NodePatrolStatus(ctx context.Context, a Actor) (domain.PRInspectionNodeStatus, error) {
	out := domain.PRInspectionNodeStatus{Cards: []domain.PRInspectionNodeCardStatus{}}
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		n, e := nodeConsoleActor(tx, a)
		if e != nil {
			return e
		}
		out.NodeID = n.ID
		p, e := getProject(tx)
		if errors.Is(e, domain.ErrNotFound) {
			return nil
		}
		if e != nil {
			return e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		out.ProjectID = p.ID
		out.Enabled = cfg.Enabled && !n.Draining && !n.DisabledNewWork
		out.ProjectPaused = p.Paused
		cards, e := store.List[domain.PRInspectionCard](tx, prInspectionCardKind)
		if e != nil {
			return e
		}
		for _, c := range cards {
			g, st, e := currentPRNodePatrolGrant(tx, p, cfg, c, n)
			if e != nil {
				return e
			}
			if g == nil {
				continue
			}
			row := domain.PRInspectionNodeCardStatus{ID: c.ID, NodeID: n.ID, Summary: c.Summary, TaskID: g.TaskID, LastSuccess: st.LastSuccess, FailureCode: st.FailureCode, Attempts: st.Attempt}
			if !st.LastAttempt.IsZero() {
				row.LastAttempt = &st.LastAttempt
			}
			if !st.NextCheck.IsZero() {
				row.NextCheck = &st.NextCheck
			}
			if st.LastSuccessReceiptID != "" {
				var record PRNodePatrolRecord
				if e = tx.Get(prNodePatrolReceiptKind, st.LastSuccessReceiptID, &record); e != nil {
					return e
				}
				if record.Source == "runner_advisory" && record.CardID == c.ID && record.NodeID == n.ID && record.Receipt.Valid() && record.Receipt.Grant.RepositoryID == cfg.RepositoryID {
					row.Observation = record.Receipt.Observation
					row.ViewerCurrent = out.Enabled && !out.ProjectPaused && currentPRViewer(record, g, st, w.Service.Now())
					if !row.ViewerCurrent && row.Observation != nil {
						copyObservation := *row.Observation
						copyObservation.ViewerAccountID = 0
						row.Observation = &copyObservation
					}
					row.ObservationHead = record.Receipt.Grant.Head
					row.ObservationBase = record.Receipt.Grant.Base
				}
			}
			out.Cards = append(out.Cards, row)
		}
		sort.Slice(out.Cards, func(i, j int) bool { return out.Cards[i].Summary.Number < out.Cards[j].Summary.Number })
		return nil
	})
	return out, e
}
