//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/apiclient"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/runner"
	"coordica/internal/runtime"
	"coordica/internal/runtimedsh"
	"coordica/internal/store"
)

type assignedDSHResumeHost struct {
	data, runID, state string
	host               dshRuntimeHost
	access             dshRuntimeAccess
	pair               dshPair
	api                *apiclient.Client
}

func dshAssignedResumeCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("assignment-resume", flag.ContinueOnError)
	data := flags.String("paired-runner-data", "", "Absolute data directory of the original paired Runner")
	runID := flags.String("run", "", "Original Center Run ID")
	status := flags.Bool("status", false, "Read persisted resume and turn receipts without starting a process")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*data) {
		return runtime.ErrInvalid
	}
	op, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	host, err := loadAssignedDSHResumeHost(op, *data, *runID)
	if err != nil {
		return err
	}
	if *status {
		return host.readStatus(op)
	}
	return host.execute(op, assignedDSHResumeAttempt{showReceipt: true})
}

func loadAssignedDSHResumeHost(ctx context.Context, data, runID string) (assignedDSHResumeHost, error) {
	result := assignedDSHResumeHost{data: data, runID: runID}
	state, err := assignedDSHState(data, runID)
	if err != nil {
		return result, err
	}
	result.state = state
	pair, api, err := loadDshPair(data)
	if err != nil {
		return result, err
	}
	if err := pair.verify(ctx, api); err != nil {
		return result, err
	}
	result.pair, result.api = pair, api
	host, digest, err := readAssignedDSHHost(data)
	if err != nil {
		return result, err
	}
	if err := checkDshRuntimeDB(state); err != nil {
		return result, err
	}
	result.host = host
	result.access, err = readDshRuntimeAccess(state, digest)
	return result, err
}

func (h assignedDSHResumeHost) credential() runtime.Credential {
	return runtime.Credential{PrincipalID: dshPrincipal, Token: h.access.Token}
}

func (h assignedDSHResumeHost) checkIdentity(origin runtime.DSHAssignmentOrigin, binding runtime.Binding) error {
	if origin.RunID != h.runID || origin.NodeID != h.pair.node || origin.TrustScope != h.pair.authority ||
		binding.Config.InstanceConfigRef != "dsh-host:"+h.access.HostDigest || binding.Config.Target.WorkspaceRef != "dsh-host:"+h.access.HostDigest {
		return runtime.ErrConflict
	}
	return nil
}

func (h assignedDSHResumeHost) readStatus(ctx context.Context) error {
	db, err := store.OpenReadOnly(ctx, filepath.Join(h.state, "runtime.db"))
	if err != nil {
		return err
	}
	view, err := runtime.New(db).ReadDSHAssignedResume(ctx, h.credential(), h.access.BindingID)
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	if err := h.checkIdentity(view.Origin, view.Binding); err != nil {
		return err
	}
	record, err := requestDSHResumeAuthorization(ctx, h.api, "GET", resumeAuthorizationPath(h.runID), "", nil)
	if err != nil {
		return err
	}
	if record.TaskID != view.Origin.TaskID || record.Evidence.Scope.BindingID != view.Binding.ID ||
		view.AuthorizationID != "" && view.AuthorizationID != record.ID {
		return runtime.ErrConflict
	}
	if view.Dispatch.DispatchID != "" && view.Dispatch != record.DispatchClaim() {
		return runtime.ErrConflict
	}
	if prepared := view.Preparation; prepared != nil && (prepared.AuthorizationID != record.ID || prepared.Evidence != record.Evidence ||
		prepared.ConfirmationID != record.Followup.ID || prepared.InputSHA256 != record.Followup.InputSHA256 ||
		prepared.ExpiresAtMS != record.Followup.ExpiresAtMS) {
		return runtime.ErrConflict
	}
	return writeAssignedDSHResumeStatus(record, view)
}

type assignedDSHResumeAttempt struct {
	request      *domain.DSHResumeAuthorization
	beforeLaunch func(domain.DSHResumeAuthorization) error
	showReceipt  bool
}

func (h assignedDSHResumeHost) execute(ctx context.Context, attempt assignedDSHResumeAttempt) (err error) {
	unlock, err := lockDshRuntimeRoot(h.state)
	if err != nil {
		return err
	}
	defer unlock()
	db, err := store.Open(filepath.Join(h.state, "runtime.db"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	ledger := runtime.New(db)
	proof, err := ledger.ReadDSHAssignmentEvidence(ctx, h.credential(), h.access.BindingID)
	if err != nil {
		return err
	}
	if err := h.checkIdentity(proof.Origin, proof.Binding); err != nil {
		return err
	}
	view, err := assignmentEvidenceFromCenter(ctx, h.api, proof)
	if err != nil {
		return err
	}
	evidence, err := dshResumeEvidence(view, proof)
	if err != nil {
		return err
	}
	return h.resume(ctx, db, ledger, proof, view.TaskID, evidence, attempt)
}

func (h assignedDSHResumeHost) resume(ctx context.Context, db *store.Store, ledger *runtime.Ledger,
	proof runtime.DSHAssignmentProof, taskID string, evidence domain.DSHResumeEvidence, attempt assignedDSHResumeAttempt,
) (err error) {
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	var claimed domain.DSHResumeAuthorization
	native := assignedDSHNative(h.host, runner.AssignmentWorkspace(h.data, h.runID), h.state)
	native.BeforeResume = func(check context.Context) error {
		return h.recheckResumeBeforeWire(check, ledger, proof, claimed)
	}
	port, err := runtimedsh.New(lifetime, proof.Binding.Config, native)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, port.Close()) }()
	producer, err := runtime.NewBindingProducer(db, port.Config(), port)
	if err != nil {
		return err
	}
	claimed, err = claimDSHResumeAuthorization(ctx, h.api, taskID, evidence, true, attempt.request)
	if err != nil {
		return fmt.Errorf("DSH execution claim unavailable; native resume not started: %w", err)
	}
	if err := recheckDSHResumeClaim(ctx, h.data, claimed); err != nil {
		_, resultErr := h.sendResumeResult(ctx, claimed, domain.DSHResumeResult{State: domain.DSHResumeNotSent})
		return errors.Join(fmt.Errorf("DSH resume not sent after claim recheck: %w", err), resultErr)
	}
	if attempt.beforeLaunch != nil {
		if err := attempt.beforeLaunch(claimed); err != nil {
			_, resultErr := h.sendResumeResult(ctx, claimed, domain.DSHResumeResult{State: domain.DSHResumeNotSent})
			return errors.Join(err, resultErr)
		}
	}
	return h.resumeAndReport(ctx, producer, ledger, proof, claimed, attempt.showReceipt)
}

func (h assignedDSHResumeHost) recheckResumeBeforeWire(ctx context.Context, ledger *runtime.Ledger,
	proof runtime.DSHAssignmentProof, claimed domain.DSHResumeAuthorization,
) error {
	pair, api, err := loadDshPair(h.data)
	if err != nil {
		return err
	}
	if pair != h.pair || pair.verify(ctx, api) != nil {
		return runtime.ErrForbidden
	}
	view, err := ledger.ReadDSHAssignedResume(ctx, h.credential(), proof.Binding.ID)
	if err != nil {
		return err
	}
	if view.Origin != proof.Origin || view.Binding.State != "resuming" || view.AuthorizationID != claimed.ID || view.CommandID != view.Binding.CommandID {
		return runtime.ErrConflict
	}
	current, err := assignmentEvidenceFromCenter(ctx, api, proof)
	if err != nil {
		return err
	}
	evidence, err := dshResumeEvidence(current, proof)
	if err != nil {
		return err
	}
	if !matchesDSHResumeAuthorization(claimed, current.TaskID, evidence, domain.DSHResumeDispatchPending) {
		return runtime.ErrConflict
	}
	fresh, err := requestDSHResumeAuthorization(ctx, api, "GET", resumeAuthorizationPath(h.runID), "", nil)
	if err == nil && fresh != claimed {
		return runtime.ErrConflict
	}
	return err
}

func (h assignedDSHResumeHost) resumeAndReport(ctx context.Context, producer *runtime.BindingProducer, ledger *runtime.Ledger,
	proof runtime.DSHAssignmentProof, claimed domain.DSHResumeAuthorization, showReceipt bool,
) error {
	binding, runErr := producer.ResumeAssignedDSH(ctx, h.credential(), runtime.BindingRequest{Key: "dsh-assigned-resume-" + claimed.ID,
		BindingID: proof.Binding.ID, ExpectedVersion: proof.Binding.Version, Generation: proof.Binding.Generation},
		runtime.DSHAssignedResume{AuthorizationID: claimed.ID, ProofDigest: proof.Digest})
	if runErr == nil {
		_, runErr = releaseDshRuntime(ctx, ledger, producer, h.credential(), binding)
	}
	verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	view, err := ledger.ReadDSHAssignedResume(verify, h.credential(), proof.Binding.ID)
	result := domain.DSHResumeResult{State: domain.DSHResumeUnknown}
	if err == nil && view.Origin == proof.Origin {
		result = assignedDSHResumeResult(claimed, view)
	}
	updated, sendErr := h.sendResumeResult(verify, claimed, result)
	if sendErr != nil {
		return errors.Join(runErr, err, fmt.Errorf("DSH local outcome %s; Center result was not confirmed: %w", result.State, sendErr))
	}
	if result.State == domain.DSHResumeNotSent {
		runErr = errors.New("DSH resume was not sent")
	} else if result.State == domain.DSHResumeUnknown {
		runErr = errors.Join(runtime.ErrOutcomeUnknown, runErr)
	}
	if err != nil || !showReceipt {
		return errors.Join(runErr, err)
	}
	return errors.Join(runErr, writeAssignedDSHResumeStatus(updated, view))
}

func assignedDSHResumeResult(claimed domain.DSHResumeAuthorization, view runtime.DSHAssignedResumeView) domain.DSHResumeResult {
	if view.NativeOutcome == "no_local_intent" && view.Binding.Generation == claimed.Evidence.Scope.BindingGeneration {
		return domain.DSHResumeResult{State: domain.DSHResumeNotSent}
	}
	if view.AuthorizationID != claimed.ID || view.Binding.ID != claimed.Evidence.Scope.BindingID ||
		view.Binding.Generation != claimed.Evidence.Scope.BindingGeneration+1 {
		return domain.DSHResumeResult{State: domain.DSHResumeUnknown}
	}
	result := domain.DSHResumeResult{State: domain.DSHResumeUnknown, CommandID: view.CommandID}
	if view.NativeOutcome == "confirmed" && view.ReleaseID != "" {
		result.State, result.ReleaseID = domain.DSHResumeConfirmed, view.ReleaseID
	}
	if view.NativeOutcome == "not_sent" {
		result.State = domain.DSHResumeNotSent
	}
	return result
}

func (h assignedDSHResumeHost) sendResumeResult(ctx context.Context, claimed domain.DSHResumeAuthorization,
	result domain.DSHResumeResult,
) (domain.DSHResumeAuthorization, error) {
	report, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	request := domain.DSHResumeSettlement{AuthorizationID: claimed.ID, Result: result}
	path := "/api/v1/runs/" + h.runID + "/dsh-resume-result"
	record, err := requestDSHResumeAuthorization(report, h.api, "POST", path, app.ID("dsh_resume_result_"), request)
	if err == nil && (record.ID != claimed.ID || record.TaskID != claimed.TaskID || record.Evidence != claimed.Evidence ||
		record.State != result.State || record.Result != result) {
		err = runtime.ErrConflict
	}
	return record, err
}

func resumeAuthorizationPath(runID string) string {
	return "/api/v1/runs/" + runID + "/dsh-resume-authorization"
}

func writeAssignedDSHResumeStatus(record domain.DSHResumeAuthorization, view runtime.DSHAssignedResumeView) error {
	outcome := view.NativeOutcome
	if outcome == "no_local_intent" && record.State == domain.DSHResumeDispatchPending {
		outcome = "unknown"
	}
	if outcome == "no_local_intent" && record.State == domain.DSHResumeNotSent {
		outcome = "not_sent"
	}
	saved, reason, err := localDispatchEvidence(record, view)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Authorization     domain.DSHResumeAuthorization   `json:"authorization"`
		BindingGeneration int64                           `json:"binding_generation"`
		NativeOutcome     string                          `json:"native_outcome"`
		CommandID         string                          `json:"command_id,omitempty"`
		ReleaseID         string                          `json:"release_id,omitempty"`
		Preparation       *runtime.DSHFollowupPreparation `json:"local_preparation,omitempty"`
		OriginalReport    *domain.DSHDispatchReport       `json:"original_dispatch_report,omitempty"`
		ReportEvidence    string                          `json:"dispatch_report_evidence,omitempty"`
		Turns             []runtime.TurnResult            `json:"turns"`
	}{record, view.Binding.Generation, outcome, view.CommandID, view.ReleaseID, view.Preparation, saved, reason, view.Turns})
}
