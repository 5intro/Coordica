package app

import (
	"context"
	"reflect"
	"sort"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// TestExecutions reads historical evidence without dispatching, changing
// acceptance, refreshing a candidate or granting node access. The Owner
// already sees these checks in their source records. Node receipt output
// remains intentionally unavailable at the Center.
func (s *Service) TestExecutions(ctx context.Context, a Actor) ([]domain.TestExecution, error) {
	out := []domain.TestExecution{}
	if err := owner(a); err != nil {
		return out, err
	}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		runs, err := store.List[domain.Run](tx, "run")
		if err != nil {
			return err
		}
		candidates, err := store.List[domain.Candidate](tx, "candidate")
		if err != nil {
			return err
		}
		p, err := getProject(tx)
		if err != nil {
			return err
		}
		current, err := store.List[nodeDeliveryBinding](tx, "node_delivery")
		if err != nil {
			return err
		}
		history, err := store.List[nodeDeliveryBinding](tx, "node_delivery_history")
		if err != nil {
			return err
		}
		out = executionRecords(p.ID, runs, candidates, append(current, history...))
		external, err := store.List[domain.TestExecution](tx, "external_ci_reference")
		if err != nil {
			return err
		}
		out = append(out, external...)
		sort.SliceStable(out, func(i, j int) bool {
			a, b := executionTime(out[i]), executionTime(out[j])
			if !a.Equal(b) {
				return a.After(b)
			}
			return out[i].ID < out[j].ID
		})
		return nil
	})
	return out, err
}

func recordedTime(v time.Time) *time.Time {
	if v.IsZero() {
		return nil
	}
	return &v
}

func recordedResult(checks []domain.CheckResult, complete bool) string {
	for _, c := range checks {
		if !c.Passed || c.ExitCode != 0 {
			return "failed"
		}
	}
	if complete && len(checks) > 0 {
		return "passed"
	}
	return "unknown"
}

func runTestExecution(r domain.Run) (domain.TestExecution, bool) {
	v := domain.TestExecution{ID: "run:" + r.ID, Source: "run", TaskID: r.TaskID, NodeID: r.NodeID,
		RunID: r.ID, CandidateID: r.CandidateID, Commit: r.Head, StartedAt: recordedTime(r.StartedAt),
		CompletedAt: r.FinishedAt, Execution: r.State, Detail: r.Detail, Checks: r.CheckResults}
	if r.Kind == "validation" {
		v.Source, v.Commit = "candidate_validation", r.Base
	}
	if r.TestReport != nil {
		v.Source, v.Commit, v.SuiteID, v.Checks = "suite", r.TestReport.Commit, r.TestReport.SuiteID, r.TestReport.Checks
	}
	// A planned report or zero-check start is not an executed test.
	if len(v.Checks) == 0 {
		return v, false
	}
	if _, err := gitops.ParseOID(v.Commit); err != nil {
		v.Commit = ""
	}
	complete := r.Quiescent && r.FinishedAt != nil && r.State == "succeeded"
	v.Result = recordedResult(v.Checks, complete)
	return v, true
}

func deliveryTestExecution(projectID string, b nodeDeliveryBinding) (domain.TestExecution, bool) {
	g, r := b.Grant, b.LastReceipt
	if projectID != g.ProjectID || g.DeliveryID == "" || r == nil || r.Evidence == nil ||
		!reflect.DeepEqual(r.Grant, g) || r.Evidence.Head != g.Spec.Head || len(r.Evidence.Checks) == 0 {
		return domain.TestExecution{}, false
	}
	if _, err := gitops.ParseOID(g.Spec.Head); err != nil {
		return domain.TestExecution{}, false
	}
	if len(r.Evidence.Checks) > len(g.Checks) {
		return domain.TestExecution{}, false
	}
	for i, c := range r.Evidence.Checks {
		if c.Name != g.Checks[i].Name || c.Output != "" {
			return domain.TestExecution{}, false
		}
	}
	passedStage := r.Stage == "branch_pending" || r.Stage == "pr_pending" || r.Stage == "review_wait" || r.Stage == "merge_pending" || r.Stage == "merged"
	complete := passedStage && r.Evidence.Quiescent && r.Evidence.SelfReview == "reviewed" && domain.ChecksPassed(g.Checks, r.Evidence.Checks)
	state := "unknown"
	if r.Evidence.Quiescent {
		state = "completed"
	}
	result := recordedResult(r.Evidence.Checks, complete)
	if r.Stage == "test_failed" {
		state, result = "failed", "failed"
	}
	return domain.TestExecution{ID: "delivery:" + g.DeliveryID, Source: "node_delivery", TaskID: g.TaskID, NodeID: g.NodeID,
		RunID: g.RunID, CandidateID: g.CandidateID, Commit: g.Spec.Head, ObservedAt: recordedTime(b.TestObservedAt),
		Execution: state, Result: result, Detail: r.WaitReason, Checks: r.Evidence.Checks}, true
}

func executionRecords(projectID string, runs []domain.Run, candidates []domain.Candidate, deliveries []nodeDeliveryBinding) []domain.TestExecution {
	out := []domain.TestExecution{}
	seen := map[string]bool{}
	for _, r := range runs {
		if v, ok := runTestExecution(r); ok {
			out = append(out, v)
			seen[v.ID] = true
		}
	}
	for _, c := range candidates {
		if len(c.Checks) == 0 {
			continue
		}
		// Legacy candidate checks without a matching persisted validation Run
		// can still be viewed, without inventing a host, date or execution success.
		duplicate := false
		for _, v := range out {
			if v.Source == "candidate_validation" && v.CandidateID == c.ID && v.Commit == c.Commit && reflect.DeepEqual(v.Checks, c.Checks) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		if _, err := gitops.ParseOID(c.Commit); err != nil {
			continue
		}
		out = append(out, domain.TestExecution{ID: "candidate:" + c.ID, Source: "candidate_legacy", TaskID: c.TaskID,
			CandidateID: c.ID, Commit: c.Commit, Execution: "unknown", Result: recordedResult(c.Checks, false), Detail: c.Detail, Checks: c.Checks})
	}
	for _, b := range deliveries {
		if v, ok := deliveryTestExecution(projectID, b); ok && !seen[v.ID] {
			out = append(out, v)
			seen[v.ID] = true
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := executionTime(out[i]), executionTime(out[j])
		if !a.Equal(b) {
			return a.After(b)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func executionTime(v domain.TestExecution) time.Time {
	for _, t := range []*time.Time{v.CompletedAt, v.ObservedAt, v.StartedAt} {
		if t != nil {
			return *t
		}
	}
	return time.Time{}
}

// A Runner can only view actual execution evidence bound to its own persisted
// Run identity and project. The existing local diagnostic view is not an
// authorization to export raw logs from Center to other nodes.
func ownTestExecutions(tx *store.Tx, projectID, nodeID string) ([]domain.TestExecution, error) {
	runs, err := store.List[domain.Run](tx, "run")
	if err != nil {
		return nil, err
	}
	owned := map[string]domain.Run{}
	ownRuns := []domain.Run{}
	for _, r := range runs {
		if r.NodeID == nodeID {
			owned[r.ID] = r
			ownRuns = append(ownRuns, r)
		}
	}
	current, err := store.List[nodeDeliveryBinding](tx, "node_delivery")
	if err != nil {
		return nil, err
	}
	history, err := store.List[nodeDeliveryBinding](tx, "node_delivery_history")
	if err != nil {
		return nil, err
	}
	ownDeliveries := []nodeDeliveryBinding{}
	for _, b := range append(current, history...) {
		r, ok := owned[b.Grant.RunID]
		if ok && b.Grant.NodeID == nodeID && b.Grant.ProjectID == projectID && b.Grant.TaskID == r.TaskID {
			ownDeliveries = append(ownDeliveries, b)
		}
	}
	result := executionRecords(projectID, ownRuns, nil, ownDeliveries)
	for i := range result {
		// Keep existing privacy boundary: receipt view exports no original
		// command output, full environment, local paths or freeform run detail.
		result[i].Detail = ""
		result[i].Checks = append([]domain.CheckResult{}, result[i].Checks...)
		for j := range result[i].Checks {
			result[i].Checks[j].Output = ""
		}
	}
	return result, nil
}
