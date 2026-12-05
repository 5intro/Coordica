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
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*data) {
		return runtime.ErrInvalid
	}
	state, err := assignedDSHState(*data, *runID)
	if err != nil {
		return err
	}
	pair, api, err := loadDshPair(*data)
	if err != nil {
		return err
	}
	if err := pair.verify(ctx, api); err != nil {
		return err
	}
	host, digest, err := readAssignedDSHHost(*data)
	if err != nil {
		return err
	}
	read, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	origin, binding, count, err := readAssignedDSHProof(read, *data, state, *runID, host, digest, pair)
	if err != nil {
		return err
	}
	view, err := assignmentEvidenceFromCenter(read, api, origin, binding, count)
	if err != nil {
		return err
	}
	if *stage {
		view, err = stageDSHAssignmentCorrection(read, api, view, binding.NativeID.Value)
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

func readAssignedDSHProof(ctx context.Context, data, state, runID string, host dshRuntimeHost, digest string, pair dshPair,
) (runtime.DSHAssignmentOrigin, runtime.Binding, int, error) {
	var absent runtime.DSHAssignmentOrigin
	if err := checkDshRuntimeDB(state); err != nil {
		return absent, runtime.Binding{}, 0, err
	}
	access, err := readDshRuntimeAccess(state, digest)
	if err != nil {
		return absent, runtime.Binding{}, 0, err
	}
	db, err := store.OpenReadOnly(ctx, filepath.Join(state, "runtime.db"))
	if err != nil {
		return absent, runtime.Binding{}, 0, err
	}
	credential := runtime.Credential{PrincipalID: dshPrincipal, Token: access.Token}
	origin, binding, turns, err := runtime.New(db).ReadDSHAssignmentEvidence(ctx, credential, access.BindingID)
	if err := errors.Join(err, db.Close()); err != nil {
		return absent, runtime.Binding{}, 0, err
	}
	if origin.RunID != runID || origin.NodeID != pair.node || origin.TrustScope != pair.authority ||
		binding.Config.InstanceConfigRef != "dsh-host:"+digest || binding.Config.Target.WorkspaceRef != "dsh-host:"+digest {
		return absent, runtime.Binding{}, 0, runtime.ErrConflict
	}
	// Reuses the exact physical workspace, state, executable and authority
	// checks from the native port. With an existing ResumeScope it opens
	// no process and creates no replacement files or storage.
	port, err := runtimedsh.New(ctx, binding.Config, assignedDSHNative(host, runner.AssignmentWorkspace(data, runID), state))
	if err != nil {
		return absent, runtime.Binding{}, 0, err
	}
	if err := port.Close(); err != nil {
		return absent, runtime.Binding{}, 0, err
	}
	return origin, binding, turns, nil
}

func assignmentEvidenceFromCenter(ctx context.Context, api *apiclient.Client, origin runtime.DSHAssignmentOrigin,
	binding runtime.Binding, count int,
) (dshAssignmentEvidenceView, error) {
	current, err := readDSHCenterAssignment(ctx, api, origin.RunID)
	if err != nil {
		return dshAssignmentEvidenceView{}, err
	}
	task, run := current.Task, current.Run
	if !matchesDSHCenterAssignment(current, origin) || task.HoldReason != "human_decision" || task.CurrentCandidateID != "" ||
		run.Version <= origin.RunVersion || run.State != "stopped" || !run.Quiescent || run.FinishedAt == nil ||
		run.SessionID != binding.NativeID.Value {
		return dshAssignmentEvidenceView{}, runtime.ErrConflict
	}
	view := dshAssignmentEvidenceView{
		TaskID: task.ID, Turns: count, Status: "awaiting_owner_link",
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
