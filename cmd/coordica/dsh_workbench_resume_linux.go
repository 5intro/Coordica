//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/apiclient"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/runner"
	"coordica/internal/runtime"
	"coordica/internal/store"
	"golang.org/x/sys/unix"
)

func configureDSHWorkbenchResume(r *runner.Runner) error {
	cfg := r.Config()
	api, err := apiclient.New(cfg.CenterURL, cfg.Token, cfg.TLSCA)
	if err != nil {
		return err
	}
	pilot := dshWorkbenchPilot{dispatch: r.DSHFollowupExecution, data: cfg.DataDir, pair: dshPair{node: cfg.NodeID, authority: api.TrustScope()}, api: api}
	r.DSHWorkbenchResume = pilot.tick
	return nil
}

type dshWorkbenchPilot struct {
	dispatch bool
	data     string
	pair     dshPair
	api      *apiclient.Client
}

func (p dshWorkbenchPilot) tick(ctx context.Context, idle bool) (bool, error) {
	if err := p.reconcile(ctx); err != nil {
		return true, err
	}
	if !idle {
		return false, nil
	}
	read, stop := context.WithTimeout(ctx, 5*time.Second)
	raw, err := p.api.Do(read, "GET", "/api/v1/runner/dsh-resume-request", "", nil)
	stop()
	if err != nil {
		return false, err
	}
	var requested *domain.DSHResumeAuthorization
	if err := json.Unmarshal(raw, &requested); err != nil || requested == nil {
		return false, err
	}
	if requested.Followup.Dispatch.State == domain.DSHDispatchRequested {
		if !p.dispatch {
			return false, runtime.ErrForbidden
		}
		err := p.executeDispatch(ctx, *requested)
		recheck, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		held := p.reconcile(recheck)
		return held != nil, errors.Join(err, held)
	}
	if requested.State == domain.DSHResumeAuthorized && requested.Followup.State == domain.DSHFollowupPrepareRequested {
		op, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return false, p.prepareFollowup(op, *requested)
	}
	if requested.State != domain.DSHResumeRequested || !requested.Workbench || requested.ID == "" || requested.Evidence.Scope.NodeID != p.pair.node {
		return false, runtime.ErrConflict
	}
	op, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	host, err := loadAssignedDSHResumeHost(op, p.data, requested.Evidence.Scope.RunID)
	if err != nil {
		return false, err
	}
	if host.pair != p.pair {
		return false, runtime.ErrForbidden
	}
	attempt := assignedDSHResumeAttempt{request: requested, beforeLaunch: p.mark}
	runErr := host.execute(op, attempt)
	clean, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	holdErr := p.reconcile(clean)
	return holdErr != nil, errors.Join(runErr, holdErr)
}

func (p dshWorkbenchPilot) marker() string {
	return filepath.Join(p.data, runner.DSHWorkbenchResumeMarker)
}

func (p dshWorkbenchPilot) mark(claimed domain.DSHResumeAuthorization) error {
	if _, err := os.Lstat(p.marker()); !errors.Is(err, os.ErrNotExist) {
		return runtime.ErrConflict
	}
	raw, err := json.Marshal(claimed)
	if err != nil {
		return err
	}
	return localfile.WritePrivate(p.marker(), raw)
}

func (p dshWorkbenchPilot) reconcile(ctx context.Context) error {
	if _, err := os.Lstat(p.marker()); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	dir, err := openDshRuntimeDir(p.data)
	if err != nil {
		return err
	}
	raw, err := readDshRuntimePrivate(dir, runner.DSHWorkbenchResumeMarker, 16<<10)
	_ = unix.Close(dir)
	if err != nil {
		return err
	}
	var pending domain.DSHResumeAuthorization
	if json.Unmarshal(raw, &pending) != nil {
		return runtime.ErrConflict
	}
	oldResume := pending.State == domain.DSHResumeDispatchPending && pending.Workbench
	secondTurn := pending.State == domain.DSHResumeAuthorized && pending.Followup.Dispatch.State == domain.DSHDispatchTaken
	if (!oldResume && !secondTurn) || pending.ID == "" ||
		pending.Evidence.Scope.NodeID != p.pair.node {
		return runtime.ErrConflict
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	h, err := loadAssignedDSHResumeHost(check, p.data, pending.Evidence.Scope.RunID)
	if err != nil {
		return err
	}
	if h.pair != p.pair {
		return runtime.ErrForbidden
	}
	db, err := store.OpenReadOnly(check, filepath.Join(h.state, "runtime.db"))
	if err != nil {
		return err
	}
	view, err := runtime.New(db).ReadDSHAssignedResume(check, h.credential(), h.access.BindingID)
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	if h.checkIdentity(view.Origin, view.Binding) != nil || !dshWorkbenchQuiescent(pending, view) {
		return runtime.ErrStopUnconfirmed
	}
	if secondTurn && view.SavedReport != nil {
		if !p.dispatch {
			return runtime.ErrStopUnconfirmed
		}
		if err := h.reconcileDispatchReport(check, pending, view); err != nil {
			return err
		}
	}
	return os.Remove(p.marker())
}

func dshWorkbenchQuiescent(pending domain.DSHResumeAuthorization, view runtime.DSHAssignedResumeView) bool {
	scope, binding := pending.Evidence.Scope, view.Binding
	if !binding.CleanupStopped || binding.ID != scope.BindingID || view.Origin.TaskID != pending.TaskID ||
		app.Hash(binding.NativeID.Value) != pending.Evidence.NativeSessionDigest {
		return false
	}
	return binding.Generation == scope.BindingGeneration && binding.Version == scope.BindingVersion && view.AuthorizationID == "" ||
		binding.Generation == scope.BindingGeneration+1 && view.AuthorizationID == pending.ID
}
