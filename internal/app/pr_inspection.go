package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"coordica/internal/domain"
	githubhost "coordica/internal/github"
	"coordica/internal/store"
)

// The observation worker is independent of the integration worker. Its
// interface contains only reads; GitHub publication and task scheduling
// authorities cannot be obtained through this ledger.
type PRInspectionHost interface {
	ListInspectedPRs(context.Context, string, int64) (int64, []domain.PRInspectionSummary, error)
	ReadInspectedPR(context.Context, string, domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error)
}

type PRInspection struct {
	Service *Service
	Host    PRInspectionHost
	mu      sync.Mutex
}

const (
	prInspectionConfigKind      = "pr_inspection_config"
	prInspectionCardKind        = "pr_inspection_card"
	prInspectionRoundKind       = "pr_inspection_round"
	prInspectionBindingKind     = "pr_inspection_binding"
	prInspectionDefaultInterval = 300
	prInspectionBatch           = 3
)

type prInspectionRoundRecord struct {
	CardID string                   `json:"card_id"`
	Round  domain.PRInspectionRound `json:"round"`
}
type prInspectionBindingRecord struct {
	CardID  string                     `json:"card_id"`
	Binding domain.PRInspectionBinding `json:"binding"`
}

func readPRInspectionConfig(tx *store.Tx, p domain.Project) (domain.PRInspectionConfig, error) {
	cfg := domain.PRInspectionConfig{ProjectID: p.ID, IntervalSeconds: prInspectionDefaultInterval}
	err := tx.Get(prInspectionConfigKind, p.ID, &cfg)
	if errors.Is(err, domain.ErrNotFound) {
		err = nil
	}
	return cfg, err
}

func prCardID(project string, repoID int64, n int) string {
	return "pr_" + Hash(fmt.Sprintf("%s/%d/%d", project, repoID, n))
}

func (w *PRInspection) Status(ctx context.Context, a Actor) (domain.PRInspectionStatus, error) {
	out := domain.PRInspectionStatus{AdapterConfigured: w.Host != nil, Cards: []domain.PRInspectionCard{}}
	if err := owner(a); err != nil {
		return out, err
	}
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		out.ProjectPaused = p.Paused
		out.Config, err = readPRInspectionConfig(tx, p)
		if err != nil {
			return err
		}
		cards, err := store.List[domain.PRInspectionCard](tx, prInspectionCardKind)
		if err != nil {
			return err
		}
		for _, c := range cards {
			if c.ProjectID == p.ID && c.Summary.RepositoryID == out.Config.RepositoryID {
				// The list carries only current evidence identity/time and counts;
				// detailed rows are read from the one selected card.
				if c.LatestRound != nil {
					round := *c.LatestRound
					c.EvidenceCounts = domain.PRInspectionEvidenceCounts{Reviews: len(round.Reviews), Comments: len(round.Comments), Checks: len(round.Checks), ChangedFiles: len(round.ChangedFiles)}
					round.Reviews = nil
					round.Comments = nil
					round.Checks = nil
					round.ChangedFiles = nil
					c.LatestRound = &round
				}
				out.Cards = append(out.Cards, c)
			}
		}
		sort.Slice(out.Cards, func(i, j int) bool { return out.Cards[i].Summary.Number < out.Cards[j].Summary.Number })
		return nil
	})
	return out, err
}

func (w *PRInspection) Configure(ctx context.Context, a Actor, key string, in domain.PRInspectionSettings) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	if in.IntervalSeconds < 60 || in.IntervalSeconds > 3600 {
		return nil, domain.Fail("invalid_input", "巡检周期必须在 60–3600 秒内")
	}
	return w.Service.mutate(ctx, a, key, "pr_inspection.settings", in, func(tx *store.Tx) (any, error) {
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		repo, e := domain.GitHubRepository(p.RepositoryURL)
		if e != nil {
			return nil, e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return nil, e
		}
		if e = version(cfg.Version, in.ExpectedVersion); e != nil {
			return nil, e
		}
		// A renamed/replaced remote is not silently considered the same
		// repository. Existing observation records are kept; reset requires
		// another explicit project migration path (not implemented).
		if cfg.Repository != "" && !strings.EqualFold(cfg.Repository, repo) {
			return nil, domain.Fail("conflict", "巡检仓库身份已改变，先核对原仓库历史")
		}
		cfg.Repository = repo
		cfg.Enabled = in.Enabled
		cfg.IntervalSeconds = in.IntervalSeconds
		cfg.Version++
		cfg.NextCheck = nil
		cfg.Failures = 0
		cfg.FailureCode = ""
		if e = tx.Put(prInspectionConfigKind, p.ID, cfg); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.settings", p.ID, fmt.Sprintf("enabled=%t interval_seconds=%d", cfg.Enabled, cfg.IntervalSeconds)); e != nil {
			return nil, e
		}
		return cfg, nil
	})
}

func (w *PRInspection) CheckNow(ctx context.Context, a Actor, key string, expectedVersion int64) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	return w.Service.mutate(ctx, a, key, "pr_inspection.check", expectedVersion, func(tx *store.Tx) (any, error) {
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return nil, e
		}
		if e = version(cfg.Version, expectedVersion); e != nil {
			return nil, e
		}
		if !cfg.Enabled || p.Paused {
			return nil, domain.Fail("conflict", "巡检未启用或项目已暂停")
		}
		// A manual scan does not bypass a remote rate-limit backoff.
		if cfg.Failures > 0 && cfg.NextCheck != nil && w.Service.Now().Before(*cfg.NextCheck) {
			return nil, domain.Fail("busy", "上次读取失败；等待退避时间后再查")
		}
		cfg.Version++
		cfg.NextCheck = nil
		if e = tx.Put(prInspectionConfigKind, p.ID, cfg); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.check", p.ID, "Owner requested a read-only scan"); e != nil {
			return nil, e
		}
		return cfg, nil
	})
}

func (w *PRInspection) Bind(ctx context.Context, a Actor, key, id string, in domain.PRInspectionBindingRequest) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	if !reasonValid(in.Reason) || in.NodeID == "" || !domain.ChatIdentifier.MatchString(in.NodeID) || in.TaskID != "" && !domain.ChatIdentifier.MatchString(in.TaskID) {
		return nil, domain.Fail("invalid_input", "请确认主责节点及归属原因")
	}
	return w.Service.mutate(ctx, a, key, "pr_inspection.bind."+id, in, func(tx *store.Tx) (any, error) {
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return nil, e
		}
		var card domain.PRInspectionCard
		if e = tx.Get(prInspectionCardKind, id, &card); e != nil {
			return nil, e
		}
		if card.ProjectID != p.ID || card.Summary.RepositoryID != cfg.RepositoryID {
			return nil, domain.ErrNotFound
		}
		if e = version(card.Version, in.ExpectedVersion); e != nil {
			return nil, e
		}
		if e = validShareNode(tx, in.NodeID); e != nil {
			return nil, e
		}
		if in.TaskID != "" {
			var t domain.Task
			if e = tx.Get("task", in.TaskID, &t); e != nil {
				return nil, e
			}
			n, e := developmentNode(tx, t)
			if e != nil {
				return nil, e
			}
			if n == "" || n != in.NodeID {
				return nil, domain.Fail("conflict", "PR 归属必须匹配原任务的已确认主责节点")
			}
		}
		b := domain.PRInspectionBinding{At: w.Service.Now(), Actor: a.ID, NodeID: in.NodeID, TaskID: in.TaskID, Reason: in.Reason}
		if card.Binding != nil && card.Binding.NodeID == b.NodeID && card.Binding.TaskID == b.TaskID {
			return card, nil
		}
		card.Version++
		card.Binding = &b
		if e = tx.Put(prInspectionBindingKind, ID("prbind_"), prInspectionBindingRecord{CardID: card.ID, Binding: b}); e != nil {
			return nil, e
		}
		if e = tx.Put(prInspectionCardKind, card.ID, card); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.bind", card.ID, "observational PR attribution only"); e != nil {
			return nil, e
		}
		return card, nil
	})
}

func (w *PRInspection) History(ctx context.Context, a Actor, id string) (domain.PRInspectionHistory, error) {
	return w.HistoryPage(ctx, a, id, 0, 0)
}

func (w *PRInspection) HistoryPage(ctx context.Context, a Actor, id string, roundBefore, bindingBefore int64) (domain.PRInspectionHistory, error) {
	out := domain.PRInspectionHistory{Rounds: []domain.PRInspectionRound{}, Bindings: []domain.PRInspectionBinding{}}
	if e := owner(a); e != nil {
		return out, e
	}
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		if e = tx.Get(prInspectionCardKind, id, &out.Card); e != nil {
			return e
		}
		if out.Card.ProjectID != p.ID || out.Card.Summary.RepositoryID != cfg.RepositoryID {
			return domain.ErrNotFound
		}
		rounds, next, e := store.PRInspectionHistoryPage[prInspectionRoundRecord](tx, prInspectionRoundKind, id, roundBefore, 20)
		out.RoundNext = next
		if e != nil {
			return e
		}
		for _, r := range rounds {
			if r.CardID == id {
				out.Rounds = append(out.Rounds, r.Round)
			}
		}
		bindings, next, e := store.PRInspectionHistoryPage[prInspectionBindingRecord](tx, prInspectionBindingKind, id, bindingBefore, 20)
		out.BindingNext = next
		if e != nil {
			return e
		}
		for _, b := range bindings {
			if b.CardID == id {
				out.Bindings = append(out.Bindings, b.Binding)
			}
		}
		return nil
	})
	return out, err
}

func samePRRound(a, b domain.PRInspectionRound) bool {
	a.ObservedAt = time.Time{}
	b.ObservedAt = time.Time{}
	return reflect.DeepEqual(a, b)
}

func (w *PRInspection) finishScan(ctx context.Context, cfg domain.PRInspectionConfig, repoID int64, summaries []domain.PRInspectionSummary, observed map[int]domain.PRInspectionRound, failures map[int]string, nextCursor int, scanErr error) error {
	return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		current, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		// Recheck project, enabled policy version and repository identity
		// after network I/O. A delayed read cannot overwrite a new setting.
		if p.Paused || current.ProjectID != cfg.ProjectID || current.Version != cfg.Version || !current.Enabled {
			return nil
		}
		repo, e := domain.GitHubRepository(p.RepositoryURL)
		if e != nil || !strings.EqualFold(repo, cfg.Repository) {
			return nil
		}
		now := w.Service.Now()
		current.LastAttempt = &now
		interval := time.Duration(current.IntervalSeconds) * time.Second
		if scanErr != nil {
			current.FailureCode = githubhost.InspectionErrorCode(scanErr)
			current.Failures = min(current.Failures+1, 8)
			next := now.Add(min(interval*time.Duration(1<<current.Failures), time.Hour))
			current.NextCheck = &next
			return tx.Put(prInspectionConfigKind, p.ID, current)
		}
		if repoID <= 0 || current.RepositoryID != 0 && repoID != current.RepositoryID {
			return domain.Fail("conflict", "仓库稳定 ID 不一致")
		}
		current.RepositoryID = repoID
		current.Cursor = nextCursor
		for _, summary := range summaries {
			if summary.RepositoryID != repoID || summary.Number <= 0 {
				return domain.Fail("conflict", "巡检 PR 仓库不一致")
			}
			id := prCardID(p.ID, repoID, summary.Number)
			var card domain.PRInspectionCard
			e = tx.Get(prInspectionCardKind, id, &card)
			if errors.Is(e, domain.ErrNotFound) {
				card = domain.PRInspectionCard{ID: id, ProjectID: p.ID, Version: 1, Summary: summary}
			} else if e != nil {
				return e
			} else {
				// The list must not roll back an observation obtained after it.
				if card.Summary.UpdatedAt.After(summary.UpdatedAt) {
					continue
				}
				if !reflect.DeepEqual(card.Summary, summary) {
					card.Version++
					card.Summary = summary
				}
			}
			if round, ok := observed[summary.Number]; ok {
				// Only the Center worker writes this authoritative observation.
				round.Source = "center"
				round.ObserverNodeID = ""
				if round.Head != card.Summary.Head || round.Base != card.Summary.Base {
					return domain.Fail("conflict", "巡检证据与固定提交不符")
				}
				if card.LatestRound == nil || !samePRRound(*card.LatestRound, round) {
					if e = tx.Put(prInspectionRoundKind, ID("prround_"), prInspectionRoundRecord{CardID: id, Round: round}); e != nil {
						return e
					}
					card.Version++
				}
				card.LatestRound = &round
				if e = recordPRReviewIssues(tx, p, card, round); e != nil {
					return e
				}
				card.EvidenceFailure = ""
				card.EvidenceAttempt = &now
			} else if code, ok := failures[summary.Number]; ok {
				card.EvidenceFailure = code
				card.EvidenceAttempt = &now
			}
			if e = tx.Put(prInspectionCardKind, id, card); e != nil {
				return e
			}
		}
		if len(failures) == 0 {
			current.LastSuccess = &now
			current.FailureCode = ""
			current.Failures = 0
		} else {
			current.FailureCode = "evidence_read_incomplete"
			current.Failures = min(current.Failures+1, 8)
			interval = min(interval*time.Duration(1<<current.Failures), time.Hour)
		}
		next := now.Add(interval)
		current.NextCheck = &next
		return tx.Put(prInspectionConfigKind, p.ID, current)
	})
}

func (w *PRInspection) Tick(ctx context.Context) error {
	if !w.mu.TryLock() {
		return nil
	}
	defer w.mu.Unlock()
	var cfg domain.PRInspectionConfig
	var p domain.Project
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var e error
		p, e = getProject(tx)
		if e != nil {
			return e
		}
		cfg, e = readPRInspectionConfig(tx, p)
		return e
	})
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.Paused || !cfg.Enabled || cfg.NextCheck != nil && w.Service.Now().Before(*cfg.NextCheck) {
		return nil
	}
	repo, repoErr := domain.GitHubRepository(p.RepositoryURL)
	if repoErr != nil || !strings.EqualFold(repo, cfg.Repository) {
		return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
			currentProject, e := getProject(tx)
			if e != nil {
				return e
			}
			current, e := readPRInspectionConfig(tx, currentProject)
			if e != nil {
				return e
			}
			if current.ProjectID != cfg.ProjectID || current.Version != cfg.Version || currentProject.Paused || !current.Enabled {
				return nil
			}
			now := w.Service.Now()
			current.LastAttempt = &now
			current.FailureCode = "repository_identity_mismatch"
			next := now.Add(time.Hour)
			current.NextCheck = &next
			return tx.Put(prInspectionConfigKind, currentProject.ID, current)
		})
	}
	if w.Host == nil {
		return w.Service.DB.Update(ctx, func(tx *store.Tx) error {
			current, e := readPRInspectionConfig(tx, p)
			if e != nil {
				return e
			}
			if current.Version != cfg.Version || !current.Enabled {
				return nil
			}
			now := w.Service.Now()
			current.LastAttempt = &now
			current.FailureCode = "adapter_unconfigured"
			next := now.Add(time.Duration(current.IntervalSeconds) * time.Second)
			current.NextCheck = &next
			return tx.Put(prInspectionConfigKind, p.ID, current)
		})
	}
	scanCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	repoID, summaries, err := w.Host.ListInspectedPRs(scanCtx, p.RepositoryURL, cfg.RepositoryID)
	if err != nil {
		return w.finishScan(ctx, cfg, 0, nil, nil, nil, cfg.Cursor, err)
	}
	rounds := map[int]domain.PRInspectionRound{}
	failures := map[int]string{}
	// Bounded fair rotation. Closed PRs remain visible and are revisited to
	// capture edits/reopens; drafts are observed only, not queued as work.
	next := 0
	if len(summaries) > 0 {
		start := cfg.Cursor % len(summaries)
		// To avoid starving old closed evidence, all PRs rotate
		// in stable PR-number order, regardless of update-time ordering.
		for i := 0; i < min(prInspectionBatch, len(summaries)); i++ {
			idx := (start + i) % len(summaries)
			expected := summaries[idx]
			current, round, e := w.Host.ReadInspectedPR(scanCtx, p.RepositoryURL, expected)
			if e != nil {
				failures[expected.Number] = githubhost.InspectionErrorCode(e)
			} else if current.Number != expected.Number || current.RepositoryID != repoID {
				failures[expected.Number] = "invalid_pr_identity"
			} else {
				summaries[idx] = current
				rounds[current.Number] = round
			}
			next = (idx + 1) % len(summaries)
			// Do not continue sending requests after a known rate-limit error.
			if failures[expected.Number] == "rate_limited" || failures[expected.Number] == "access_denied_or_rate_limited" || scanCtx.Err() != nil {
				break
			}
		}
	}
	return w.finishScan(ctx, cfg, repoID, summaries, rounds, failures, next, nil)
}
