//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/runner"
	"coordica/internal/runtime"
	"coordica/internal/runtimedsh"
	"coordica/internal/store"
)

func (p dshWorkbenchPilot) executeDispatch(ctx context.Context, request domain.DSHResumeAuthorization) error {
	scope := request.Evidence.Scope
	if !p.dispatch || scope.NodeID != p.pair.node || request.State != domain.DSHResumeAuthorized || request.Followup.Dispatch.State != domain.DSHDispatchRequested {
		return runtime.ErrForbidden
	}
	until := time.UnixMilli(request.Followup.ResourceHold.UntilMS)
	op, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	h, err := loadAssignedDSHResumeHost(op, p.data, scope.RunID)
	if err != nil {
		return err
	}
	if h.pair != p.pair {
		return runtime.ErrForbidden
	}
	unlock, err := lockDshRuntimeRoot(h.state)
	if err != nil {
		return err
	}
	defer unlock()
	db, err := store.Open(filepath.Join(h.state, "runtime.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	ledger := runtime.New(db)
	proof, err := ledger.ReadDSHAssignmentEvidence(op, h.credential(), scope.BindingID)
	if err != nil {
		return err
	}
	if err = h.checkIdentity(proof.Origin, proof.Binding); err != nil {
		return err
	}
	view, err := ledger.ReadDSHAssignedResume(op, h.credential(), scope.BindingID)
	if err != nil {
		return err
	}
	prep := view.Preparation
	if prep == nil || prep.Evidence != request.Evidence || prep.AuthorizationID != request.ID || prep.ConfirmationID != request.Followup.ID ||
		prep.InputSHA256 != request.Followup.InputSHA256 || prep.TargetGeneration != request.Followup.Dispatch.TargetGeneration ||
		prep.ExpiresAtMS < until.UnixMilli() || prep.Ordinal != 2 || proof.Digest != request.Evidence.LocalProofDigest {
		return runtime.ErrConflict
	}
	if err = recheckDSHResumeClaim(op, p.data, request); err != nil {
		return err
	}

	ref := request.DispatchClaim()
	path := "/api/v1/runs/" + scope.RunID + "/dsh-dispatch-"
	command := domain.DSHDispatchCommand{Claim: ref}
	native := h.nativeForDispatch(ledger, proof, request.ID, path, &command)
	port, err := runtimedsh.New(op, proof.Binding.Config, native)
	if err != nil {
		return err
	}
	defer port.Close()
	producer, err := runtime.NewBindingProducer(db, port.Config(), port)
	if err != nil {
		return err
	}

	start := time.Now()
	delivery, budgetDeadline, err := h.takeDispatch(op, path, request, start)
	if err != nil {
		return err
	}
	claimed := delivery.Authorization
	budgetTimer := time.AfterFunc(time.Until(budgetDeadline), cancel)
	defer budgetTimer.Stop()
	if err = p.mark(claimed); err != nil {
		return err
	}
	if err = recheckDSHResumeClaim(op, p.data, claimed); err != nil {
		return err
	}

	b, runErr := producer.ResumeAssignedDSH(op, h.credential(), runtime.BindingRequest{BindingID: scope.BindingID, ExpectedVersion: scope.BindingVersion,
		Generation: scope.BindingGeneration, Key: "dsh-dispatch-" + ref.DispatchID}, runtime.DSHAssignedResume{AuthorizationID: request.ID,
		ProofDigest: proof.Digest, Dispatch: ref, DispatchUntilMS: until.UnixMilli()})
	if runErr == nil {
		_, turnErr := producer.RunAssignedDSHFollowup(op, h.credential(), runtime.TurnRunRequest{BindingID: b.ID, Generation: b.Generation, ExpectedVersion: b.Version,
			Ordinal: 2, Text: delivery.Input}, ref)
		_, closeErr := releaseDshRuntime(op, ledger, producer, h.credential(), b)
		runErr = errors.Join(turnErr, closeErr)
	}
	read, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	seconds := min(claimed.Followup.ResourceHold.Seconds, max(int64(1), int64((time.Since(start)+time.Second-1)/time.Second)))
	report, err := ledger.RecordDSHDispatchResult(read, h.credential(), claimed, command, proof.Origin, seconds)
	if err != nil {
		return errors.Join(runErr, err)
	}
	_, resultErr := requestDSHResumeAuthorization(read, h.api, "POST", path+"report", "dispatch_result_"+ref.DispatchID, report)
	return errors.Join(runErr, resultErr)
}

func (h assignedDSHResumeHost) nativeForDispatch(ledger *runtime.Ledger, proof runtime.DSHAssignmentProof, authorizationID, path string, command *domain.DSHDispatchCommand) runtimedsh.LocalConfig {
	ref := command.Claim
	native := assignedDSHNative(h.host, runner.AssignmentWorkspace(h.data, ref.Evidence.Scope.RunID), h.state)
	native.BeforeResume = func(check context.Context) error {
		v, err := ledger.ReadDSHAssignedResume(check, h.credential(), ref.Evidence.Scope.BindingID)
		if err != nil {
			return err
		}
		if v.Origin != proof.Origin || v.Dispatch != ref || v.AuthorizationID != authorizationID || v.Binding.State != "resuming" || v.CommandID != v.Binding.CommandID ||
			v.Binding.Generation != ref.TargetGeneration {
			return runtime.ErrConflict
		}
		command.OpenCommandID = v.CommandID
		return h.dispatchFence(check, path+"open", *command, domain.DSHDispatchOpening)
	}
	native.BeforePrompt = func(check context.Context, b runtime.Binding) error {
		if b.ID != ref.Evidence.Scope.BindingID || b.CommandID != command.OpenCommandID || b.Generation != ref.TargetGeneration || b.NativeID != proof.Binding.NativeID {
			return runtime.ErrConflict
		}
		return h.dispatchFence(check, path+"prompt", *command, domain.DSHDispatchSending)
	}
	return native
}

func (h assignedDSHResumeHost) takeDispatch(ctx context.Context, path string, request domain.DSHResumeAuthorization, started time.Time) (domain.DSHFollowupDelivery, time.Time, error) {
	ref := request.DispatchClaim()
	raw, err := h.api.Do(ctx, "POST", path+"take", app.ID("dispatch_take_"), ref)
	var delivery domain.DSHFollowupDelivery
	if err != nil {
		return delivery, time.Time{}, err
	}
	if err := json.Unmarshal(raw, &delivery); err != nil {
		return domain.DSHFollowupDelivery{}, time.Time{}, runtime.ErrConflict
	}
	claimed := request
	claimed.Followup.ResourceHold.State = domain.DSHResourcesCommitted
	claimed.Followup.Dispatch.State = domain.DSHDispatchTaken
	taken := delivery.Authorization.Followup.Dispatch.TakenAtMS
	claimed.Followup.Dispatch.TakenAtMS = taken
	remaining := claimed.Followup.ResourceHold.UntilMS - taken
	if claimed != delivery.Authorization || taken <= 0 || remaining <= 0 ||
		remaining > claimed.Followup.ResourceHold.Seconds*1000 || app.Hash(delivery.Input) != ref.InputSHA256 {
		return domain.DSHFollowupDelivery{}, time.Time{}, runtime.ErrConflict
	}
	// Bound the local process using the Center's remaining interval and the
	// local monotonic time before the one-time request, even if clocks differ.
	deadline := started.Add(time.Duration(remaining) * time.Millisecond)
	if !time.Now().Before(deadline) {
		return domain.DSHFollowupDelivery{}, time.Time{}, context.DeadlineExceeded
	}
	return delivery, deadline, nil
}

func (h assignedDSHResumeHost) dispatchFence(ctx context.Context, path string, command domain.DSHDispatchCommand, state string) error {
	pair, api, err := loadDshPair(h.data)
	if err != nil {
		return err
	}
	if pair != h.pair || pair.verify(ctx, api) != nil {
		return runtime.ErrForbidden
	}
	r, err := requestDSHResumeAuthorization(ctx, api, "POST", path, app.ID("dispatch_fence_"), command)
	if err != nil {
		return err
	}
	if r.DispatchClaim() != command.Claim || r.Followup.Dispatch.OpenCommandID != command.OpenCommandID || r.Followup.Dispatch.State != state ||
		r.Followup.ResourceHold.State != domain.DSHResourcesCommitted || time.Now().UnixMilli() >= r.Followup.ResourceHold.UntilMS {
		return runtime.ErrConflict
	}
	return ctx.Err()
}

// Reconcile a report, never the prompt. The scoped GET is necessary even if
// a previous POST timed out: the Center may already have committed it.
func (h assignedDSHResumeHost) reconcileDispatchReport(ctx context.Context, pending domain.DSHResumeAuthorization, view runtime.DSHAssignedResumeView) error {
	report, err := view.OriginalDispatchReport(pending)
	if err != nil {
		return err
	}
	if report == nil {
		return runtime.ErrStopUnconfirmed
	}
	current, err := requestDSHResumeAuthorization(ctx, h.api, "GET", resumeAuthorizationPath(h.runID), "", nil)
	if err != nil {
		return err
	}
	if current.ID != pending.ID || current.TaskID != pending.TaskID || current.DispatchClaim() != report.Command.Claim ||
		current.Followup.Dispatch.TakenAtMS != pending.Followup.Dispatch.TakenAtMS ||
		current.Followup.Dispatch.OpenCommandID != report.Command.OpenCommandID {
		return runtime.ErrConflict
	}
	if current.Followup.Dispatch.State == domain.DSHDispatchSending && current.State == domain.DSHResumeAuthorized &&
		current.Followup.ResourceHold.State == domain.DSHResourcesCommitted {
		path := "/api/v1/runs/" + h.runID + "/dsh-dispatch-report"
		current, err = requestDSHResumeAuthorization(ctx, h.api, "POST", path, "dispatch_result_"+report.Command.Claim.DispatchID, *report)
		if err != nil {
			return err
		}
	}
	if current.ID != pending.ID || current.TaskID != pending.TaskID || current.DispatchClaim() != report.Command.Claim ||
		current.Followup.Dispatch.OpenCommandID != report.Command.OpenCommandID || current.Followup.Dispatch.Receipt != report.Receipt ||
		current.Followup.Dispatch.State != domain.DSHDispatchSettled || current.State != domain.DSHResumeConfirmed ||
		current.Followup.ResourceHold.State != domain.DSHResourcesSettled || current.Result.ReleaseID != report.Receipt.ReleaseID {
		return runtime.ErrConflict
	}
	return nil
}

// This diagnostic reads the original ledger. No status here admits execution.
func localDispatchEvidence(r domain.DSHResumeAuthorization, v runtime.DSHAssignedResumeView) (*domain.DSHDispatchReport, string, error) {
	if r.Followup.Dispatch.ID == "" {
		return nil, "", nil
	}
	report, err := v.OriginalDispatchReport(r)
	if err != nil {
		return nil, "", err
	}
	if report != nil {
		return report, "original_report_verified", nil
	}
	if v.Dispatch != r.DispatchClaim() {
		return nil, "matching_dispatch_unconfirmed", nil
	}
	if v.ReleaseID == "" || v.Binding.State != "released" || !v.Binding.CleanupStopped {
		return nil, "process_stop_unconfirmed", nil
	}
	if len(v.Turns) == 2 && v.Turns[1].ReleaseCommandID == v.ReleaseID {
		switch v.Turns[1].Status {
		case "completed", "rejected", "interrupted", "failed":
			return nil, "original_metered_report_missing", nil
		}
	}
	return nil, "second_turn_terminal_unconfirmed", nil
}
