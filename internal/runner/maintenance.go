package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
)

type maintenanceRequest struct {
	ctx    context.Context
	commit func() error
	result chan error
}

// RequestMaintenance asks the original Runner loop to stop admitting work at
// its next serial boundary. It neither cancels running work nor treats an
// elapsed lease or missing heartbeat as stop evidence. Once accepted it
// waits for the exact decision; a timed-out send cannot execute later.
func (r *Runner) RequestMaintenance(ctx context.Context, commit func() error) error {
	if r.maintenance == nil || commit == nil {
		return maintenanceBlock("runner_maintenance_unavailable", "原 Runner 维护入口不可用。", "核对原节点程序和监督器。")
	}
	req := maintenanceRequest{ctx: ctx, commit: commit, result: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return maintenanceBlock("runner_maintenance_unconfirmed", "Runner 尚未到达安全维护边界。", "等待原执行返回或核对节点回执后重试。")
	case r.maintenance <- req:
	}
	return <-req.result
}

// At this point no new claim or recovery/flush call can be in flight on the
// admission loop. The active map and every unresolved spool or claim receipt
// still matter independently; capacity or heartbeat is not proof of quiescence.
func (r *Runner) decideMaintenance(req maintenanceRequest) bool {
	err := req.ctx.Err()
	if err == nil {
		err = r.maintenanceReadyExceptClaim()
		if err == nil {
			err = r.retirePendingClaim(req.ctx)
		}
		if err == nil {
			err = r.maintenanceReady()
		}
	}
	if err == nil {
		err = req.commit()
	}
	req.result <- err
	return err == nil
}
func (r *Runner) maintenanceReady() error {
	if err := r.maintenanceReadyExceptClaim(); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(r.config.DataDir, "claim.json")); !errors.Is(err, os.ErrNotExist) {
		return maintenanceBlock("runner_claim_unsettled", "原 Runner 领取回执尚未核对。", "等待 Center 核对原领取请求；不得清除回执。")
	}
	return nil
}
func (r *Runner) maintenanceReadyExceptClaim() error {
	if r.dshProbeBlocksAdmission() {
		return maintenanceBlock("runner_dsh_discovery_unsettled", "DSH 探测停止回执尚未确认。", "在节点诊断中核对原探测进程。")
	}
	if r.preflightBlocked() {
		return maintenanceBlock("runner_preflight_stop_unconfirmed", "原生预检执行树尚未确认停止。", "在节点诊断中核对原预检停止证据。")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.active) != 0 {
		return maintenanceBlock("runner_execution_active", "Runner 仍持有执行。", "等待原执行及其进程树实际停止。")
	}
	pending, err := nodedelivery.PendingReceipts(r.config.DataDir, false)
	if err != nil {
		return err
	}
	if len(pending) != 0 {
		return maintenanceBlock("runner_delivery_receipt_pending", "Runner 尚有节点交付回执未交接。", "等待原回执与 Center 对账。")
	}
	uncertain, err := nodedelivery.UncertainLocalTest(r.config.DataDir)
	if err != nil {
		return err
	}
	if uncertain {
		return maintenanceBlock("runner_delivery_check_unsettled", "节点本地交付检查尚未确认停止。", "核对原本地检查及其执行树。")
	}
	if len(r.active) != 0 {
		return maintenanceBlock("runner_execution_active", "Runner 仍持有执行。", "等待原执行及其进程树实际停止。")
	}
	if r.DSHAssignment != nil || r.DSHWorkbenchResume != nil || r.DSHFollowupExecution {
		return maintenanceBlock("runner_dsh_update_unsupported", "当前 DSH 跟进执行方式尚不支持在线更新。", "保留跟进记录，等待兼容维护路径。")
	}
	entries, err := os.ReadDir(filepath.Join(r.config.DataDir, "spool"))
	if err != nil || len(entries) != 0 {
		return maintenanceBlock("runner_spool_pending", "Runner 尚有未交接的执行结果。", "等待原节点向 Center 交接结果并确认回执。")
	}
	for _, name := range []string{DSHWorkbenchResumeMarker} {
		if _, e := os.Lstat(filepath.Join(r.config.DataDir, name)); !errors.Is(e, os.ErrNotExist) {
			return maintenanceBlock("runner_native_receipt_pending", "Runner 原领取或原生执行停止回执待核对。", "核对原进程、领取及回执。")
		}
	}
	return nil
}

// A failed/lost claim response is never interpreted as absence of an
// assignment. Only the Center's atomic exact-key retirement receipt authorizes
// removal; a real assignment or an older Center leaves the file intact.
func (r *Runner) retirePendingClaim(ctx context.Context) error {
	path := filepath.Join(r.config.DataDir, "claim.json")
	var pending claimPending
	err := readJSON(path, &pending)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || pending.Key == "" {
		return maintenanceBlock("runner_claim_unsettled", "原领取回执格式不完整。", "核对原记录，不能删除或重新领取。")
	}
	var receipt domain.ClaimRetirement
	if _, err = r.json(ctx, "POST", "/api/v1/runner/claim-retire", pending.Key, pending.Request, &receipt); err != nil {
		return maintenanceBlock("runner_claim_unsettled", "未能核对原领取请求回执。", "等待与 Center 恢复连接后重新核对原领取请求。")
	}
	if receipt.Key != pending.Key || receipt.State != "sealed_no_assignment" {
		return maintenanceBlock("runner_claim_unsettled", "原领取请求尚未确认已结算。", "等待 Center 核对原领取请求。")
	}
	return os.Remove(path)
}

// StoppedMaintenanceReady is for a trusted host that has already joined the
// Runner goroutine. It checks durable records without pretending a stopped
// goroutine proves that its child processes or pending receipts are settled.
// Do not call it while Run is active.
func (r *Runner) StoppedMaintenanceReady() error { return r.maintenanceReady() }

// UpdateReadiness reports actual local blockers without retiring a pending
// claim or mutating any execution. An exact empty-claim retirement can only
// occur later inside the serialized RequestMaintenance boundary.
func (r *Runner) UpdateReadiness(phase string) domain.UpdateReadiness {
	v := domain.UpdateReadiness{Phase: phase, CheckedAt: time.Now(), Ready: true, Blockers: []domain.UpdateIssue{}, Notices: []domain.UpdateIssue{}}
	if err := r.maintenanceReadyExceptClaim(); err != nil {
		v.Ready = false
		var blocked *domain.UpdateBlocked
		if errors.As(err, &blocked) {
			v.Blockers = append(v.Blockers, blocked.Readiness.Blockers...)
		} else {
			v.Blockers = append(v.Blockers, domain.UpdateIssue{Code: "runner_receipt_unverified", Kind: "runner", Message: "无法核对 Runner 持久回执。", Impact: "可能仍有未交接的执行结果。", Action: "核对原节点回执并重新预检。"})
		}
		return v
	}
	if _, err := os.Lstat(filepath.Join(r.config.DataDir, "claim.json")); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			v.Ready = false
			v.Blockers = append(v.Blockers, domain.UpdateIssue{Code: "runner_claim_unsettled", Kind: "runner", Message: "无法读取原领取回执。", Impact: "无法证明领取已结算。", Action: "核对原领取记录；不得清除回执。"})
		} else {
			v.Notices = append(v.Notices, domain.UpdateIssue{Code: "runner_claim_retirement_required", Kind: "runner", Message: "存在原领取回执；必须在激活前获得 Center 精确结算证明。", Impact: "未获得证明不会更换程序。", Action: "保留回执并等待安全维护交接。"})
		}
	}
	return v
}
func maintenanceBlock(code, msg, action string) error {
	return &domain.UpdateBlocked{Readiness: domain.UpdateReadiness{Phase: "activation", CheckedAt: time.Now(), Ready: false, Blockers: []domain.UpdateIssue{{Code: code, Kind: "runner", Message: msg, Impact: "保留当前运行与已交付成果；不自动删除回执或重新派发。", Action: action}}, Notices: []domain.UpdateIssue{}}}
}

// OfflineStoppedDataReadiness inspects only durable records of the already
// ownership-fenced original local Runner. It constructs no clients, launches
// no agents and never retires claims. Caller must prove the original process
// and data lock ownership before trusting it.
func OfflineStoppedDataReadiness(dir string) error {
	r := &Runner{config: Config{DataDir: dir}, active: map[string]bool{}}
	return r.StoppedMaintenanceReady()
}
