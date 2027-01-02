package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// Copy only a persisted, exact-head observation by the existing GitHub
// adapter. It is evidence for a check context, not local assertion counts or
// a substitute for validation, review, acceptance, or merge policy.
func (s *Service) ReferenceExternalCI(ctx context.Context, a Actor, key, id string, in domain.ExternalCIReferenceRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if _, err := gitops.ParseOID(in.ExpectedCommit); err != nil || in.CheckID <= 0 || in.AppID <= 0 || !domain.ChatText(in.Context, 256, true) || in.Context == domain.ReviewCheckContext {
		return nil, domain.Fail("invalid_input", "需要确切提交、GitHub 检查编号与上下文")
	}
	return s.mutate(ctx, a, key, "candidate.ci_reference."+id, in, func(tx *store.Tx) (any, error) {
		var c domain.Candidate
		if err := tx.Get("candidate", id, &c); err != nil {
			return nil, err
		}
		if err := version(c.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		pr := c.PullRequest
		if c.Commit != in.ExpectedCommit || pr == nil || pr.Head != c.Commit || pr.SyncedAt.IsZero() {
			return nil, domain.Fail("conflict", "缺少与固定提交一致的已观察 CI 回执")
		}
		p, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		repo, err := domain.GitHubRepository(p.RepositoryURL)
		if err != nil {
			return nil, err
		}
		url := "https://github.com/" + repo + "/commit/" + c.Commit + "/checks"
		var match *domain.RemoteCheck
		for _, v := range pr.Checks {
			if v.ID == in.CheckID && v.AppID == in.AppID && v.Name == in.Context {
				if match != nil {
					return nil, domain.Fail("conflict", "检查身份重复")
				}
				copy := v
				match = &copy
			}
		}
		if match == nil || match.URL != url || (match.State != "success" && match.State != "failure") {
			return nil, domain.Fail("conflict", "外部检查未完成或来源不一致")
		}
		refID := "external-ci:" + Hash(fmt.Sprintf("%s:%s:%s:%d:%d", id, c.Commit, repo, match.AppID, match.ID))
		var existing domain.TestExecution
		if err = tx.Get("external_ci_reference", refID, &existing); err == nil {
			return existing, nil
		} else if !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		e := domain.TestExecution{ID: refID, Source: "external_ci", TaskID: c.TaskID, CandidateID: c.ID, Commit: c.Commit, Execution: "external_observed", Result: "unknown", ObservedAt: recordedTime(pr.SyncedAt), Checks: []domain.CheckResult{}, ExternalCI: &domain.ExternalCIReference{Repository: repo, CheckID: match.ID, AppID: match.AppID, Context: match.Name, ObservedState: match.State, URL: url, ObservedAt: pr.SyncedAt, Scope: "仅此提交的指定 GitHub App 检查上下文；未取得命令、断言数量或内部覆盖范围。"}}
		if err = tx.Put("external_ci_reference", refID, e); err != nil {
			return nil, err
		}
		return e, s.audit(tx, a, "tests.external_ci_reference", id, refID)
	})
}
