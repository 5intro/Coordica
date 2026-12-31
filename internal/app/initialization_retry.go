package app

import (
	"coordica/internal/domain"
	"coordica/internal/store"
	"fmt"
)

// A timeout never implicitly authorizes a second run. This Owner action fences
// the original, settled operation and pins a new grant without editing global
// automation preferences, the historical receipt, or the original source.
func (s *Service) retryTimedOutInitialization(tx *store.Tx, a Actor, v domain.Initialization, p domain.Project, req domain.InitializationRequest, sha string) (any, error) {
	if v.OperationID != req.RetryOperationID || v.Status != "draft" || v.Kind != req.Kind ||
		v.SourceSHA != sha || v.PolicyDigest != initializationPolicy(p) {
		return nil, domain.Fail("version_conflict", "原分析输入或状态已变化，请重新分析")
	}
	var op domain.InitializationOperation
	if err := tx.Get("initialization_operation", v.OperationID, &op); err != nil {
		return nil, err
	}
	if op.State != "failed" || !op.TimedOut || !op.Settled || !op.TreeStopped || op.InitializationVersion != v.Version {
		return nil, domain.Fail("busy", "原分析未确认超时且停止，不能重试")
	}
	if _, err := boundInitializationRequirement(tx, v.SourceRequirement); err != nil {
		return nil, err
	}
	if err := tx.Put("initialization_analysis", fmt.Sprint(v.Version), v); err != nil {
		return nil, err
	}
	v.Version++
	v.Result, v.Digest, v.Detail = nil, "", ""
	v.AvailablePaths, v.CoveredPaths, v.Omissions = []string{}, []string{}, []string{}
	v.CheckInputPaths = nil
	leader := pinnedLeader(op.Leader)
	return s.queueInitializationWithGrant(tx, a, v, req.TimeoutSeconds, &leader)
}
