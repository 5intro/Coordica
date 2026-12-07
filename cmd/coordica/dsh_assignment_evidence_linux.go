//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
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

type dshAssignmentEvidenceView struct {
	TaskID       string                       `json:"task_id"`
	Scope        domain.DSHBindingLinkRequest `json:"scope"`
	Turns        int                          `json:"completed_turns"`
	Status       string                       `json:"status"`
	LinkRevision int64                        `json:"link_revision,omitempty"`
	CorrectionID string                       `json:"correction_id,omitempty"`
}

func dshAssignmentEvidenceCommand(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("assignment-evidence", flag.ContinueOnError)
	data := flags.String("paired-runner-data", "", "Absolute Runner directory used by --dsh-assignment")
	runID := flags.String("run", "", "Original Center Run ID")
	stage := flags.Bool("stage-correction", false, "Propose the verified Binding for the Owner to confirm")
	report := flags.Bool("report-resume-evidence", false, "Report the verified original identity for Owner authorization")
	claim := flags.Bool("claim-resume-authorization", false, "Record a one-time claim without opening the native session")
	followup := flags.Bool("claim-followup-input", false, "Receive and verify the separately authorized second input once, without prompting DSH")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*data) || *stage && (*report || *claim) || *report && *claim || *followup && (*stage || *report || *claim) {
		return runtime.ErrInvalid
	}
	read, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	api, proof, err := loadDSHAssignmentProof(read, *data, *runID)
	if err != nil {
		return err
	}
	view, err := assignmentEvidenceFromCenter(read, api, proof)
	if err != nil {
		return err
	}
	if *followup {
		record, err := claimDSHFollowupInput(read, api, *data, view, proof)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(record)
	}
	if *report || *claim {
		record, err := dshResumeAuthorizationCommand(read, api, *data, view, proof, *claim)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(record)
	}
	if *stage {
		view, err = stageDSHAssignmentCorrection(read, api, view, proof.Binding.NativeID.Value)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(view)
}

func stageDSHAssignmentCorrection(ctx context.Context, api *apiclient.Client, view dshAssignmentEvidenceView,
	nativeSessionID string,
) (dshAssignmentEvidenceView, error) {
	if view.Status != "binding_link_mismatch" || view.LinkRevision < 1 || nativeSessionID == "" {
		return dshAssignmentEvidenceView{}, errors.New("DSH correction requires an existing mismatched pending link")
	}
	report := domain.DSHBindingLinkCorrectionReport{
		ExpectedRevision: view.LinkRevision, Scope: view.Scope, NativeSessionDigest: app.Hash(nativeSessionID),
	}
	raw, err := api.Do(ctx, "POST", "/api/v1/runs/"+view.Scope.RunID+"/dsh-binding-link-correction", app.ID("dsh_stage_"), report)
	if err != nil {
		return dshAssignmentEvidenceView{}, err
	}
	var link domain.DSHBindingLink
	if err := json.Unmarshal(raw, &link); err != nil {
		return dshAssignmentEvidenceView{}, err
	}
	if link.TaskID != view.TaskID || link.Revision != view.LinkRevision || link.Status != domain.DSHBindingLinkPending ||
		link.Correction == nil || link.Correction.Scope != view.Scope || link.Correction.ID == "" {
		return dshAssignmentEvidenceView{}, runtime.ErrConflict
	}
	view.Status = "correction_staged"
	view.CorrectionID = link.Correction.ID
	return view, nil
}

func loadDSHAssignmentProof(ctx context.Context, data, runID string) (*apiclient.Client, runtime.DSHAssignmentProof, error) {
	state, err := assignedDSHState(data, runID)
	if err != nil {
		return nil, runtime.DSHAssignmentProof{}, err
	}
	pair, api, err := loadDshPair(data)
	if err != nil {
		return nil, runtime.DSHAssignmentProof{}, err
	}
	if err := pair.verify(ctx, api); err != nil {
		return nil, runtime.DSHAssignmentProof{}, err
	}
	host, digest, err := readAssignedDSHHost(data)
	if err != nil {
		return nil, runtime.DSHAssignmentProof{}, err
	}
	proof, err := readAssignedDSHProof(ctx, data, state, runID, host, digest, pair)
	return api, proof, err
}

func readAssignedDSHProof(ctx context.Context, data, state, runID string, host dshRuntimeHost, digest string, pair dshPair,
) (runtime.DSHAssignmentProof, error) {
	if err := checkDshRuntimeDB(state); err != nil {
		return runtime.DSHAssignmentProof{}, err
	}
	access, err := readDshRuntimeAccess(state, digest)
	if err != nil {
		return runtime.DSHAssignmentProof{}, err
	}
	db, err := store.OpenReadOnly(ctx, filepath.Join(state, "runtime.db"))
	if err != nil {
		return runtime.DSHAssignmentProof{}, err
	}
	credential := runtime.Credential{PrincipalID: dshPrincipal, Token: access.Token}
	proof, err := runtime.New(db).ReadDSHAssignmentEvidence(ctx, credential, access.BindingID)
	if err := errors.Join(err, db.Close()); err != nil {
		return runtime.DSHAssignmentProof{}, err
	}
	origin, binding := proof.Origin, proof.Binding
	if origin.RunID != runID || origin.NodeID != pair.node || origin.TrustScope != pair.authority ||
		binding.Config.InstanceConfigRef != "dsh-host:"+digest || binding.Config.Target.WorkspaceRef != "dsh-host:"+digest {
		return runtime.DSHAssignmentProof{}, runtime.ErrConflict
	}
	// Reuses the exact physical workspace, state, executable and authority
	// checks from the native port. With an existing ResumeScope it opens
	// no process and creates no replacement files or storage.
	port, err := runtimedsh.New(ctx, binding.Config, assignedDSHNative(host, runner.AssignmentWorkspace(data, runID), state))
	if err != nil {
		return runtime.DSHAssignmentProof{}, err
	}
	if err := port.Close(); err != nil {
		return runtime.DSHAssignmentProof{}, err
	}
	return proof, nil
}

func assignmentEvidenceFromCenter(ctx context.Context, api *apiclient.Client, proof runtime.DSHAssignmentProof) (dshAssignmentEvidenceView, error) {
	origin, binding := proof.Origin, proof.Binding
	current, err := readDSHCenterAssignment(ctx, api, origin.RunID)
	if err != nil {
		return dshAssignmentEvidenceView{}, err
	}
	task, run := current.Task, current.Run
	if run.SessionID == "" {
		return dshAssignmentEvidenceView{}, errors.New("Center lacks the original native session receipt")
	}
	if !matchesDSHCenterAssignment(current, origin) || task.HoldReason != "human_decision" || task.CurrentCandidateID != "" ||
		run.Version <= origin.RunVersion || run.State != "stopped" || !run.Quiescent || run.FinishedAt == nil ||
		run.SessionID != binding.NativeID.Value {
		return dshAssignmentEvidenceView{}, runtime.ErrConflict
	}
	view := dshAssignmentEvidenceView{
		TaskID: task.ID, Turns: proof.CompletedTurns, Status: "awaiting_owner_link",
		Scope: domain.DSHBindingLinkRequest{RunID: run.ID, NodeID: run.NodeID, RunGeneration: run.Generation,
			TaskVersion: task.Version, RunVersion: run.Version, BindingID: binding.ID,
			BindingVersion: binding.Version, BindingGeneration: binding.Generation},
	}
	raw, err := api.Do(ctx, "GET", "/api/v1/runs/"+run.ID+"/dsh-binding-link", "", nil)
	var remote *apiclient.HTTPError
	if errors.As(err, &remote) && remote.Status == http.StatusNotFound {
		return view, nil
	}
	if err != nil {
		return dshAssignmentEvidenceView{}, err
	}
	var link domain.DSHBindingLink
	if err := json.Unmarshal(raw, &link); err != nil {
		return dshAssignmentEvidenceView{}, err
	}
	if link.TaskID != view.TaskID || link.Status != domain.DSHBindingLinkPending {
		return dshAssignmentEvidenceView{}, runtime.ErrConflict
	}
	view.LinkRevision = link.Revision
	if link.Correction != nil && link.Correction.Scope == view.Scope {
		view.CorrectionID = link.Correction.ID
	}
	view.Status = "binding_link_mismatch"
	if link.Scope == view.Scope {
		view.Status = "evidence_matches_link"
	}
	return view, nil
}

func readDSHCenterAssignment(ctx context.Context, api *apiclient.Client, runID string) (domain.Assignment, error) {
	var assignment domain.Assignment
	raw, err := api.Do(ctx, "GET", "/api/v1/runs/"+runID+"/context", "", nil)
	if err == nil {
		err = json.Unmarshal(raw, &assignment)
	}
	return assignment, err
}

func matchesDSHCenterAssignment(current domain.Assignment, origin runtime.DSHAssignmentOrigin) bool {
	task, run := current.Task, current.Run
	return !current.Project.Paused && current.Project.PolicyVersion == origin.PolicyVersion &&
		task.ID == origin.TaskID && task.State == "executing" && task.ApprovedVersion > 0 && task.Generation == origin.RunGeneration &&
		(task.CurrentRunID == "" || task.CurrentRunID == run.ID) && task.AuthorizationVersion == origin.AuthorizationVersion &&
		run.ID == origin.RunID && run.TaskID == task.ID && run.NodeID == origin.NodeID && run.Generation == origin.RunGeneration &&
		run.Version >= origin.RunVersion && run.AuthorizationVersion == origin.AuthorizationVersion &&
		run.PolicyVersion == origin.PolicyVersion && run.Base == origin.Base && run.Model == origin.Model &&
		run.Tool == "dsh" && run.Kind == "implement"
}
