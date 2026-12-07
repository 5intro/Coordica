//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/runtime"
	"coordica/internal/store"
)

// This poll handles only an explicit, expiring preparation on the original
// released assignment. No native transport or plaintext spool is created.
func (p dshWorkbenchPilot) prepareFollowup(ctx context.Context, request domain.DSHResumeAuthorization) (err error) {
	runID := request.Evidence.Scope.RunID
	if request.Evidence.Scope.NodeID != p.pair.node {
		return runtime.ErrForbidden
	}
	h, err := loadAssignedDSHResumeHost(ctx, p.data, runID)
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
	if err := recheckDSHResumeClaim(ctx, p.data, request); err != nil {
		return err
	}
	f := request.Followup
	claim := domain.DSHFollowupClaim{PrepareOnly: true, ConfirmationID: f.ID, InputSHA256: f.InputSHA256, Evidence: request.Evidence}
	path := "/api/v1/runs/" + runID
	raw, err := h.api.Do(ctx, "POST", path+"/dsh-followup-claim", app.ID("dsh_prepare_"), claim)
	if err != nil {
		return err
	}
	var delivery domain.DSHFollowupDelivery
	expected := request
	expected.Followup.State = domain.DSHFollowupPrepareTaken
	if json.Unmarshal(raw, &delivery) != nil || delivery.Authorization != expected {
		return runtime.ErrConflict
	}
	if err := recheckDSHResumeClaim(ctx, p.data, expected); err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(h.state, "runtime.db"))
	if err != nil {
		return err
	}
	err = runtime.New(db).PrepareDSHFollowup(ctx, h.credential(), expected, delivery.Input)
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	result, err := requestDSHResumeAuthorization(ctx, h.api, "POST", path+"/dsh-followup-prepared", app.ID("dsh_prepared_"), claim)
	if err != nil {
		return err
	}
	expected.Followup.State = domain.DSHFollowupPrepared
	if result != expected {
		return runtime.ErrConflict
	}
	return nil
}
