//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"coordica/internal/apiclient"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/runtime"
)

func dshResumeAuthorizationCommand(ctx context.Context, api *apiclient.Client, data string, view dshAssignmentEvidenceView,
	proof runtime.DSHAssignmentProof, claim bool,
) (domain.DSHResumeAuthorization, error) {
	evidence, err := dshResumeEvidence(view, proof)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	path := "/api/v1/runs/" + view.Scope.RunID + "/dsh-resume-"
	if !claim {
		record, err := requestDSHResumeAuthorization(ctx, api, "POST", path+"evidence", app.ID("dsh_resume_report_"), evidence)
		if err == nil && !matchesDSHResumeAuthorization(record, view.TaskID, evidence, domain.DSHResumeEvidenceVerified) {
			err = runtime.ErrConflict
		}
		return record, err
	}

	claimed, err := claimDSHResumeAuthorization(ctx, api, view.TaskID, evidence, false, nil)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	if err := recheckDSHResumeClaim(ctx, data, claimed); err != nil {
		return domain.DSHResumeAuthorization{}, fmt.Errorf("DSH claim recorded but assignment or local proof could not be revalidated: %w", err)
	}
	return claimed, nil
}

func claimDSHResumeAuthorization(ctx context.Context, api *apiclient.Client, taskID string,
	evidence domain.DSHResumeEvidence, execute bool, request *domain.DSHResumeAuthorization,
) (domain.DSHResumeAuthorization, error) {
	path := "/api/v1/runs/" + evidence.Scope.RunID + "/dsh-resume-"
	record, err := requestDSHResumeAuthorization(ctx, api, "GET", path+"authorization", "", nil)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	expected := domain.DSHResumeAuthorized
	if request != nil {
		expected = domain.DSHResumeRequested
		if record != *request || !execute {
			return domain.DSHResumeAuthorization{}, runtime.ErrConflict
		}
	}
	if !matchesDSHResumeAuthorization(record, taskID, evidence, expected) {
		return domain.DSHResumeAuthorization{}, errors.New("DSH resume requires unused Owner authorization for this local proof")
	}
	claim := domain.DSHResumeClaim{AuthorizationID: record.ID, Evidence: evidence, Execute: execute, Workbench: request != nil}
	claimed, err := requestDSHResumeAuthorization(ctx, api, "POST", path+"claim", app.ID("dsh_resume_claim_"), claim)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	state := domain.DSHResumeClaimed
	if execute {
		state = domain.DSHResumeDispatchPending
	}
	if claimed.ID != record.ID || claimed.Workbench != (request != nil) || !matchesDSHResumeAuthorization(claimed, taskID, evidence, state) {
		return domain.DSHResumeAuthorization{}, runtime.ErrConflict
	}
	return claimed, nil
}

func dshResumeEvidence(view dshAssignmentEvidenceView, proof runtime.DSHAssignmentProof) (domain.DSHResumeEvidence, error) {
	if view.Status != "evidence_matches_link" || view.LinkRevision < 1 || view.CorrectionID != "" {
		return domain.DSHResumeEvidence{}, errors.New("DSH resume requires the original Runner proof to match the current link")
	}
	return domain.DSHResumeEvidence{LinkRevision: view.LinkRevision, Scope: view.Scope,
		NativeSessionDigest: app.Hash(proof.Binding.NativeID.Value), LocalProofDigest: proof.Digest}, nil
}

func recheckDSHResumeClaim(ctx context.Context, data string, claimed domain.DSHResumeAuthorization) error {
	runID := claimed.Evidence.Scope.RunID
	api, proof, err := loadDSHAssignmentProof(ctx, data, runID)
	if err != nil {
		return err
	}
	view, err := assignmentEvidenceFromCenter(ctx, api, proof)
	if err != nil {
		return err
	}
	evidence, err := dshResumeEvidence(view, proof)
	if err != nil {
		return err
	}
	if !matchesDSHResumeAuthorization(claimed, view.TaskID, evidence, claimed.State) {
		return runtime.ErrConflict
	}
	current, err := requestDSHResumeAuthorization(ctx, api, "GET", "/api/v1/runs/"+runID+"/dsh-resume-authorization", "", nil)
	if err == nil && current != claimed {
		err = runtime.ErrConflict
	}
	return err
}

func matchesDSHResumeAuthorization(record domain.DSHResumeAuthorization, taskID string, evidence domain.DSHResumeEvidence, state string) bool {
	return record.ID != "" && record.TaskID == taskID && record.Evidence == evidence && record.State == state
}

func requestDSHResumeAuthorization(ctx context.Context, api *apiclient.Client, method, path, key string,
	input any,
) (domain.DSHResumeAuthorization, error) {
	var record domain.DSHResumeAuthorization
	raw, err := api.Do(ctx, method, path, key, input)
	if err == nil {
		err = json.Unmarshal(raw, &record)
	}
	return record, err
}

// This command verifies one delivery. It has no native port and does not turn
// a receipt (including one read back after a lost response) into a prompt.
func claimDSHFollowupInput(ctx context.Context, api *apiclient.Client, data string, view dshAssignmentEvidenceView,
	proof runtime.DSHAssignmentProof) (domain.DSHResumeAuthorization, error) {
	evidence, err := dshResumeEvidence(view, proof)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	path := "/api/v1/runs/" + view.Scope.RunID
	original, err := requestDSHResumeAuthorization(ctx, api, "GET", path+"/dsh-resume-authorization", "", nil)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	input := original.Followup
	if !matchesDSHResumeAuthorization(original, view.TaskID, evidence, domain.DSHResumeAuthorized) ||
		input.State != domain.DSHFollowupAuthorized || input.ID == "" || input.InputSHA256 == "" {
		return domain.DSHResumeAuthorization{}, errors.New("no unused Owner confirmation for a second input on this release")
	}
	claim := domain.DSHFollowupClaim{ConfirmationID: input.ID, InputSHA256: input.InputSHA256, Evidence: evidence}
	raw, err := api.Do(ctx, "POST", path+"/dsh-followup-claim", app.ID("dsh_input_claim_"), claim)
	if err != nil {
		return domain.DSHResumeAuthorization{}, err
	}
	var delivery domain.DSHFollowupDelivery
	original.Followup.State = domain.DSHFollowupClaimed
	if err := json.Unmarshal(raw, &delivery); err != nil || delivery.Authorization != original || app.Hash(delivery.Input) != input.InputSHA256 {
		return domain.DSHResumeAuthorization{}, errors.New("could not verify the one-time DSH input delivery; read the original receipt")
	}
	if err := recheckDSHResumeClaim(ctx, data, original); err != nil {
		return domain.DSHResumeAuthorization{}, fmt.Errorf("input claimed without sending; original assignment recheck failed: %w", err)
	}
	return original, nil
}
