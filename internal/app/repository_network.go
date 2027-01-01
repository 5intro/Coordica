package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
	"coordica/internal/store"
)

const repositoryHealthKind = "repository_network"
const repositoryHealthID = "current"

func repositoryIssue(tx *store.Tx) (*domain.RepositoryNetworkIssue, error) {
	var issue domain.RepositoryNetworkIssue
	if err := tx.Get(repositoryHealthKind, repositoryHealthID, &issue); errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &issue, nil
}
func safeRepositoryFailure(err error) (string, string, bool) {
	if errors.Is(err, process.ErrTreeNotStopped) || errors.Is(err, context.Canceled) {
		return "", "", false
	}
	var fault *gitops.Error
	if errors.Is(err, context.DeadlineExceeded) && errors.As(err, &fault) {
		return "network_timeout", "Git 仓库访问超时，请检查专用代理或仓库连接。", true
	}
	if code, message := gitops.NetworkFailure(err); code != "" {
		return code, message, true
	}
	var failure *gitops.Error
	if errors.As(err, &failure) && errors.Is(err, gitops.ErrGit) {
		return "git_repository", "Git 仓库访问失败，请检查中心仓库地址、目标分支和非交互授权。", true
	}
	return "", "", false
}

// Both dispatch and candidate preparation share one durable backoff: additional
// polling nodes cannot create a burst or consume a Run/repair allowance.
func (w *Integrator) repositoryBase(ctx context.Context, stage string, manual bool) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var issue *domain.RepositoryNetworkIssue
	if err := w.Service.DB.View(ctx, func(tx *store.Tx) error { var err error; issue, err = repositoryIssue(tx); return err }); err != nil {
		return "", err
	}
	now := w.Service.Now()
	if !manual && issue != nil && now.Before(issue.RetryAt) {
		return "", repositoryUnavailable(*issue)
	}
	if manual && issue != nil && now.Before(issue.LastAttempt.Add(2*time.Second)) {
		return "", repositoryUnavailable(*issue)
	}
	base, err := w.baseLocked(ctx)
	if err == nil {
		if issue != nil {
			if e := w.Service.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete(repositoryHealthKind, repositoryHealthID) }); e != nil {
				return "", e
			}
		}
		return base, nil
	}
	return "", w.storeRepositoryFailure(ctx, stage, issue, err)
}

// A direct landing must read current remote facts, never reuse cached main. The
// same durable transport gate covers dispatch, preparation and landing queries.
func (w *Integrator) repositoryQuery(ctx context.Context, p domain.Project, stage string) (gitops.OID, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var issue *domain.RepositoryNetworkIssue
	if err := w.Service.DB.View(ctx, func(tx *store.Tx) error { var e error; issue, e = repositoryIssue(tx); return e }); err != nil {
		return "", err
	}
	if issue != nil && w.Service.Now().Before(issue.RetryAt) {
		return "", repositoryUnavailable(*issue)
	}
	actual, err := w.Git.Query(ctx, p.RepositoryURL, "refs/heads/"+p.TargetBranch)
	if err != nil {
		return "", w.storeRepositoryFailure(ctx, stage, issue, err)
	}
	if issue != nil {
		if e := w.Service.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete(repositoryHealthKind, repositoryHealthID) }); e != nil {
			return "", e
		}
	}
	return actual, nil
}

func (w *Integrator) storeRepositoryFailure(ctx context.Context, stage string, issue *domain.RepositoryNetworkIssue, err error) error {
	code, message, known := safeRepositoryFailure(err)
	if !known {
		return err
	}
	now := w.Service.Now()
	failures := 1
	if issue != nil {
		failures = min(issue.Failures+1, 12)
	}
	retry := 5 * time.Second * time.Duration(1<<min(failures-1, 5))
	if retry > 2*time.Minute {
		retry = 2 * time.Minute
	}
	operation := "repository"
	var failure *gitops.Error
	if errors.As(err, &failure) {
		switch failure.Op {
		case "clone", "fetch", "ls-remote", "network":
			operation = failure.Op
		}
	}
	next := domain.RepositoryNetworkIssue{Operation: operation, Stage: stage, Code: code, Message: message, LastAttempt: now, RetryAt: now.Add(retry), Failures: failures}
	if e := w.Service.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put(repositoryHealthKind, repositoryHealthID, next) }); e != nil {
		return e
	}
	return repositoryUnavailable(next)
}

func repositoryUnavailable(issue domain.RepositoryNetworkIssue) error {
	return domain.Fail("claim_repository_unavailable", fmt.Sprintf("%s（阶段：%s；%s；下次自动重试 %s）", issue.Message, issue.Stage, issue.Code, issue.RetryAt.Format(time.RFC3339)))
}

func (w *Integrator) RetryRepositoryNetwork(ctx context.Context, a Actor) (*domain.RepositoryNetworkIssue, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	_, err := w.repositoryBase(ctx, "manual_check", true)
	var issue *domain.RepositoryNetworkIssue
	if e := w.Service.DB.View(ctx, func(tx *store.Tx) error { var e error; issue, e = repositoryIssue(tx); return e }); e != nil {
		return nil, e
	}
	if issue != nil {
		var problem *domain.Error
		if errors.As(err, &problem) && problem.Code == "claim_repository_unavailable" {
			return issue, nil
		}
	}
	return issue, err
}
func repositoryUnavailableError(err error) bool {
	var e *domain.Error
	return errors.As(err, &e) && e.Code == "claim_repository_unavailable"
}
