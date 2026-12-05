package runtime

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"coordica/internal/store"
)

// Resume claims a stopped binding under a new owner and generation. The
// provider target comes from the durable binding. A retry can inspect the
// ledger but cannot issue another request using the old release receipt.
func (p *BindingProducer) Resume(ctx context.Context, credential Credential, request BindingRequest) (Binding, error) {
	return p.resume(ctx, credential, request, nil)
}

func (p *BindingProducer) resume(ctx context.Context, credential Credential, request BindingRequest, assigned *DSHAssignedResume) (Binding, error) {
	if p == nil || ctx == nil || !identifier(request.BindingID, 128) || request.ExpectedVersion <= 0 || request.Generation <= 0 {
		return Binding{}, ErrInvalid
	}
	port, ok := p.port.(BindingResumePort)
	if !ok || !resumableBindingConfig(p.config) {
		return Binding{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return Binding{}, err
	}
	binding, claim, runVersion, err := p.claimResume(ctx, credential, request, assigned)
	if err != nil {
		return Binding{}, err
	}
	call := nativeCall(binding, claim)
	observation := NativeCreation{Outcome: "not_sent", ID: binding.NativeID}
	if ctx.Err() == nil {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		reported, callErr := port.Resume(callCtx, call, binding.NativeID)
		cancel()
		if callErr == nil && reported.Outcome == "confirmed" && reported.ID == binding.NativeID && reported.Effective == binding.Config {
			observation = reported
			finishCtx, done := context.WithTimeout(context.WithoutCancel(ctx), rpcCleanupTimeout)
			result, finishErr := p.finishResume(finishCtx, credential, binding, claim, runVersion, observation)
			done()
			if finishErr == nil {
				return result, nil
			}
		} else if callErr != nil && (reported.Outcome == "rejected" || reported.Outcome == "not_sent") &&
			(reported.ID == (NativeSessionID{}) || reported.ID == binding.NativeID) {
			observation.Outcome = reported.Outcome
		} else {
			observation.Outcome = "unknown"
		}
	}
	stopped, proof, stopErr := p.cleanup(ctx, call, binding.NativeID)
	unknownCtx, done := context.WithTimeout(context.WithoutCancel(ctx), rpcCleanupTimeout)
	defer done()
	var safeStop, safePersistence error
	if !stopped || stopErr != nil {
		safeStop = ErrStopUnconfirmed
	}
	if err := p.quarantine(unknownCtx, binding, claim, observation, stopped && stopErr == nil, proof); err != nil {
		safePersistence = ErrConflict
	}
	return Binding{}, errors.Join(ErrOutcomeUnknown, safeStop, safePersistence, p.disclosureFence(unknownCtx, credential, binding, claim))
}

func (p *BindingProducer) resumeBinding(tx *store.Tx, grant Grant, id string) (Binding, Run, error) {
	binding, task, run, err := bindingFor(tx, grant, id, true)
	if err != nil {
		return Binding{}, Run{}, err
	}
	if err = liveBinding(grant, task, run); err != nil {
		return Binding{}, Run{}, err
	}
	if binding.Config != p.config || task.RunGeneration != run.Generation || !validNative(binding.NativeID, "dsh") {
		return Binding{}, Run{}, ErrConflict
	}
	var owner string
	if err := tx.Get(kindBindingNative, bindingNativeKey(binding.Config, binding.NativeID), &owner); err != nil || owner != id {
		return Binding{}, Run{}, ErrConflict
	}
	return binding, run, nil
}

func (p *BindingProducer) claimResume(ctx context.Context, credential Credential, request BindingRequest,
	assigned *DSHAssignedResume,
) (Binding, BindingCommand, int64, error) {
	commandID, err := freshID("command")
	if err != nil {
		return Binding{}, BindingCommand{}, 0, err
	}
	var binding Binding
	var run Run
	var claim BindingCommand
	_, err = mutate(p.ledger, ctx, credential, SessionControl, request.Key, "binding.resume_claimed", request,
		func(tx *store.Tx, grant Grant) (err error) {
			binding, run, err = p.resumeBinding(tx, grant, request.BindingID)
			return err
		}, func(tx *store.Tx, _ Grant) (Binding, string, bool, error) {
			if (assigned != nil) != strings.HasPrefix(binding.Config.ProfileRef, "assigned-dsh-loopback-v1:") {
				return Binding{}, "", false, ErrForbidden
			}
			if assigned == nil {
				if err := canClaimResume(tx, binding, run, request); err != nil {
					return Binding{}, "", false, err
				}
			} else if err := claimDSHAssignedResume(tx, binding, run, request, *assigned, commandID); err != nil {
				return Binding{}, "", false, err
			}
			if binding.OwnerID == p.owner {
				return Binding{}, "", false, ErrConflict
			}
			claim = BindingCommand{ID: commandID, BindingID: binding.ID, Generation: binding.Generation + 1,
				OwnerID: p.owner, Operation: "resume", State: "inflight", PriorReleaseID: binding.CommandID}
			binding.Generation, binding.OwnerID, binding.CommandID = claim.Generation, claim.OwnerID, claim.ID
			binding.State, binding.Outcome, binding.CleanupStopped = "resuming", "inflight", false
			binding.Version++
			run.NativeDisposition, run.Version = "session_pending", run.Version+1
			if err := putNew(tx, kindBindingCommand, claim.ID, claim); err != nil {
				return Binding{}, "", false, err
			}
			if err := tx.Put(kindBinding, binding.ID, binding); err != nil {
				return Binding{}, "", false, err
			}
			return binding, binding.ID, true, tx.Put(kindRun, run.ID, run)
		})
	if err == nil && claim.ID == "" {
		// An idempotency receipt is not a new claim or proof of liveness.
		err = ErrConflict
		if binding.State == "resuming" || binding.State == "unknown" {
			err = ErrOutcomeUnknown
		}
	}
	return binding, claim, run.Version, err
}

func canClaimResume(tx *store.Tx, binding Binding, run Run, request BindingRequest) error {
	if binding.State == "resuming" || binding.State == "unknown" {
		return ErrOutcomeUnknown
	}
	if binding.Version != request.ExpectedVersion || binding.Generation != request.Generation ||
		binding.Version >= math.MaxInt64-1 || binding.Generation == math.MaxInt64 || run.Version >= math.MaxInt64-1 {
		return ErrConflict
	}
	if binding.State != "released" || binding.Outcome != "stopped" || !binding.CleanupStopped || run.NativeDisposition != "session_stopped" ||
		!identifier(binding.OwnerID, 128) {
		return ErrStopUnconfirmed
	}
	var release BindingCommand
	if err := tx.Get(kindBindingCommand, binding.CommandID, &release); err != nil || release.ID != binding.CommandID ||
		release.Operation != "release" || release.State != "completed" || release.BindingID != binding.ID ||
		release.OwnerID != binding.OwnerID || release.Generation != binding.Generation || !release.Stop.SessionClosed ||
		!scopedStop(release.Stop, nativeCall(binding, release), binding.NativeID) {
		return ErrStopUnconfirmed
	}
	turns, err := readDshTurnResults(tx, binding)
	if err != nil {
		return err
	}
	for _, result := range turns {
		if result.Status == "pending" || result.Status == "unknown" {
			return ErrOutcomeUnknown
		}
		if result.Status != "completed" || result.ReleaseCommandID == "" ||
			(result.BindingGeneration == binding.Generation && result.ReleaseCommandID != release.ID) {
			return ErrConflict
		}
	}
	return nil
}

func (p *BindingProducer) finishResume(ctx context.Context, credential Credential, claimed Binding, claim BindingCommand,
	runVersion int64, observation NativeCreation) (Binding, error) {
	var result Binding
	err := p.ledger.db.Update(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, SessionControl)
		if err != nil {
			return err
		}
		binding, run, err := p.resumeBinding(tx, grant, claimed.ID)
		if err != nil {
			return err
		}
		var command BindingCommand
		if err := tx.Get(kindBindingCommand, claim.ID, &command); err != nil {
			return err
		}
		if binding != claimed || run.Version != runVersion || run.NativeDisposition != "session_pending" || command != claim {
			return ErrConflict
		}
		binding.State, binding.Outcome, binding.Version = "ready", "confirmed", binding.Version+1
		command.State, command.Observed = "completed", observation
		run.NativeDisposition, run.Version = "session_bound", run.Version+1
		if err = tx.Put(kindBindingCommand, command.ID, command); err == nil {
			err = tx.Put(kindBinding, binding.ID, binding)
		}
		if err == nil {
			err = tx.Put(kindRun, run.ID, run)
		}
		if err == nil {
			err = audit(tx, grant.ID, "binding.resumed", binding.ID)
		}
		result = binding
		return err
	})
	return result, err
}
