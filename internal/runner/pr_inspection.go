package runner

import (
	"context"
	"coordica/internal/domain"
	githubhost "coordica/internal/github"
	"coordica/internal/localfile"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const prPatrolOutboxName = "pr-inspection-outbox.json"

type prPatrolViewer interface {
	AuthenticatedViewerID(context.Context) (int64, error)
}

type prPatrolReader interface {
	ReadFixedInspectedPR(context.Context, string, domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error)
}

func (r *Runner) prPatrolCredential() (string, string, bool) {
	repo := r.config.PRInspectionRepository
	if repo == "" {
		return "", "", false
	}
	name, e := domain.GitHubRepository("https://github.com/" + repo)
	if e != nil || name != repo {
		return "", "", false
	}
	token := r.config.PRInspectionTokenFile
	if token == "" && r.deliveryRepository() == repo {
		token = r.config.NodeDeliveryTokenFile
	}
	if !filepath.IsAbs(token) || localfile.CheckPrivate(token) != nil {
		return "", "", false
	}
	return repo, token, true
}

// Separate bounded read-only worker; no task execution slot.
func (r *Runner) startPRPatrol(ctx context.Context, workers *sync.WaitGroup, running *atomic.Bool) {
	repo, token, configured := r.prPatrolCredential()
	if !configured || !r.prPatrolSupported.Load() || !running.CompareAndSwap(false, true) {
		return
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer running.Store(false)
		bounded, cancel := context.WithTimeout(ctx, 50*time.Second)
		defer cancel()
		host, e := githubhost.New(repo, token)
		if e != nil {
			return
		}
		if e = r.prPatrolTick(bounded, repo, host); e != nil && ctx.Err() == nil {
			r.report("pr_inspection.waiting", "", "PR 只读巡检等待核对；保留原回执，不执行任务或发布")
		}
	}()
}
func (r *Runner) prPatrolOutbox() string { return filepath.Join(r.config.DataDir, prPatrolOutboxName) }
func (r *Runner) flushPRPatrol(ctx context.Context, repo string) (bool, error) {
	path := r.prPatrolOutbox()
	if _, e := os.Lstat(path); errors.Is(e, os.ErrNotExist) {
		return false, nil
	} else if e != nil {
		return true, errors.New("PR patrol outbox unavailable")
	}
	if localfile.CheckPrivate(path) != nil {
		return true, errors.New("PR patrol outbox privacy not verified")
	}
	var receipt domain.PRInspectionNodeReceipt
	if readJSON(path, &receipt) != nil || !receipt.Valid() || receipt.Grant.NodeID != r.config.NodeID || receipt.Grant.Repository != repo {
		return true, errors.New("PR patrol outbox identity mismatch; original preserved")
	}
	if !r.prPatrolSupported.Load() {
		return true, nil
	}
	// Do not mutate or resend a new receipt into an older strict decoder. Keep
	// the exact durable payload until a compatible Center is detected again.
	if receipt.Observation != nil && receipt.Observation.ViewerAccountID > 0 && !r.prViewerSupported.Load() {
		return true, nil
	}
	var ack domain.PRInspectionNodeAck
	_, e := r.json(ctx, http.MethodPost, "/api/v1/runner/pr-inspection/receipt", receipt.Grant.ID, receipt, &ack)
	if e != nil {
		var remote *apiError
		if errors.As(e, &remote) && remote.Status == 409 && remote.Problem.Code == "patrol_stale" {
			archive := filepath.Join(r.config.DataDir, "pr-inspection-stale", runName(receipt.Grant.ID)+".json")
			if e = writePrivateJSON(archive, receipt); e != nil {
				return true, errors.New("PR patrol stale receipt archive failed")
			}
			if e = os.Remove(path); e != nil {
				return true, errors.New("PR patrol receipt archive unsettled")
			}
			return true, nil
		}
		return true, errors.New("PR patrol receipt awaits acknowledgment")
	}
	if !ack.Recorded || ack.ID != receipt.Grant.ID {
		return true, errors.New("PR patrol acknowledgment not bound")
	}
	if e = os.Remove(path); e != nil {
		return true, errors.New("PR patrol acknowledgment cleanup failed")
	}
	return true, nil
}
func (r *Runner) prPatrolTick(ctx context.Context, repo string, host prPatrolReader) error {
	if !r.prPatrolSupported.Load() {
		return nil
	}
	if had, e := r.flushPRPatrol(ctx, repo); had || e != nil {
		return e
	}
	var grant *domain.PRInspectionNodeGrant
	clock, e := r.json(ctx, http.MethodGet, "/api/v1/runner/pr-inspection", "", nil, &grant)
	if e != nil {
		return errors.New("PR patrol grant unavailable")
	}
	r.prViewerSupported.Store(clock.PRViewerSupported)
	if grant == nil {
		return nil
	}
	if !grant.Valid() || grant.NodeID != r.config.NodeID || grant.Repository != repo {
		return errors.New("foreign PR patrol grant")
	}
	if !r.prPatrolSupported.Load() || ctx.Err() != nil {
		return ctx.Err()
	}
	expected := domain.PRInspectionSummary{RepositoryID: grant.RepositoryID, Number: grant.Number, Head: grant.Head, Base: grant.Base}
	current, round, e := host.ReadFixedInspectedPR(ctx, "https://github.com/"+repo+".git", expected)
	receipt := domain.PRInspectionNodeReceipt{Grant: *grant}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case e != nil:
		receipt.FailureCode = githubhost.InspectionErrorCode(e)
		if !domain.ValidPRInspectionNodeFailure(receipt.FailureCode) {
			receipt.FailureCode = "network_or_response_failure"
		}
	case current.RepositoryID != grant.RepositoryID || current.Number != grant.Number || current.Head != grant.Head || current.Base != grant.Base || round.Head != grant.Head || round.Base != grant.Base:
		receipt.FailureCode = "snapshot_changed"
	default:
		o := domain.PRInspectionNodeObservation{Reviews: []domain.PRInspectionNodeReview{}, Comments: []domain.PRInspectionNodeComment{}, Checks: []domain.PRInspectionNodeCheck{}, ChangedFiles: len(round.ChangedFiles)}
		for _, v := range round.Reviews {
			o.Reviews = append(o.Reviews, domain.PRInspectionNodeReview{ID: v.ID, AuthorID: v.AuthorID, State: v.State, Commit: v.Commit})
		}
		for _, v := range round.Comments {
			o.Comments = append(o.Comments, domain.PRInspectionNodeComment{ID: v.ID, ThreadID: v.ThreadID, AuthorID: v.AuthorID, Kind: v.Kind})
		}
		for _, v := range round.Checks {
			if v.ID == 0 {
				o.LegacyStatuses++
				continue
			}
			o.Checks = append(o.Checks, domain.PRInspectionNodeCheck{ID: v.ID, AppID: v.AppID, State: v.State})
		}
		if clock.PRViewerSupported {
			if viewer, ok := host.(prPatrolViewer); ok {
				if id, err := viewer.AuthenticatedViewerID(ctx); err == nil && id > 0 {
					o.ViewerAccountID = id
				}
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		receipt.Observation = &o
		if !receipt.Valid() {
			receipt.Observation = nil
			receipt.FailureCode = "invalid_observation"
		}
	}
	if !receipt.Valid() {
		return errors.New("PR patrol receipt invalid")
	}
	// Persist before any Center POST; replay exact payload and key after lost ack.
	if e = writePrivateJSON(r.prPatrolOutbox(), receipt); e != nil {
		return errors.New("PR patrol outbox write failed")
	}
	_, e = r.flushPRPatrol(ctx, repo)
	return e
}
