package runtime

import (
	"context"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const kindDSHAssignedResume = "runtime.dsh-assigned-resume"

// DSHAssignedResume identifies the paired Center authorization received by
// the trusted Runner. The ledger independently rechecks the original proof.
type DSHAssignedResume struct {
	AuthorizationID string
	ProofDigest     string
}

type dshAssignedResumeIntent struct {
	Scope      DSHAssignedResume
	CommandID  string
	NativeID   NativeSessionID
	Generation int64
}

type DSHAssignedResumeView struct {
	Preparation     *DSHFollowupPreparation
	Origin          DSHAssignmentOrigin
	Binding         Binding
	Turns           []TurnResult
	AuthorizationID string
	CommandID       string
	ReleaseID       string
	NativeOutcome   string
}

func (p *BindingProducer) ResumeAssignedDSH(ctx context.Context, credential Credential, request BindingRequest, assigned DSHAssignedResume) (Binding, error) {
	if !identifier(assigned.AuthorizationID, 128) || len(assigned.ProofDigest) != 64 {
		return Binding{}, ErrInvalid
	}
	return p.resume(ctx, credential, request, &assigned)
}

func claimDSHAssignedResume(tx *store.Tx, binding Binding, run Run, request BindingRequest,
	assigned DSHAssignedResume, commandID string,
) error {
	if binding.Generation != request.Generation || binding.Version != request.ExpectedVersion {
		return ErrConflict
	}
	proof, err := dshAssignmentProof(tx, binding, run)
	if err != nil {
		return err
	}
	if proof.Digest != assigned.ProofDigest {
		return ErrConflict
	}
	return putNew(tx, kindDSHAssignedResume, binding.ID, dshAssignedResumeIntent{
		Scope: assigned, CommandID: commandID, NativeID: binding.NativeID, Generation: binding.Generation + 1,
	})
}

// ReadDSHAssignedResume reads an intent and its exact command without
// reopening the native session. Older turns retain their original release.
func (l *Ledger) ReadDSHAssignedResume(ctx context.Context, credential Credential, bindingID string) (DSHAssignedResumeView, error) {
	var view DSHAssignedResumeView
	err := l.db.View(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, Read)
		if err != nil {
			return err
		}
		binding, _, _, err := bindingFor(tx, grant, bindingID, false)
		if err != nil {
			return err
		}
		var evidence dshAssignmentEvidence
		if err := tx.Get(kindDSHAssignment, bindingID, &evidence); err != nil {
			return err
		}
		if evidence.BindingID != binding.ID || !assignmentBindingScope(evidence.Origin, binding) {
			return ErrConflict
		}
		turns, err := readDshTurnResults(tx, binding)
		if err != nil {
			return err
		}
		view = DSHAssignedResumeView{Origin: evidence.Origin, Binding: binding, Turns: turns, NativeOutcome: "no_local_intent"}
		view.Preparation, err = readDSHPreparation(tx, binding, evidence.Origin)
		if err != nil {
			return err
		}
		return readDSHAssignedResumeObservation(tx, &view)
	})
	return view, err
}

func readDSHAssignedResumeObservation(tx *store.Tx, view *DSHAssignedResumeView) error {
	binding := view.Binding
	var intent dshAssignedResumeIntent
	err := tx.Get(kindDSHAssignedResume, binding.ID, &intent)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var command BindingCommand
	if err := tx.Get(kindBindingCommand, intent.CommandID, &command); err != nil {
		return err
	}
	if command.ID != intent.CommandID || command.BindingID != binding.ID || command.Operation != "resume" ||
		command.Generation != intent.Generation || command.Generation != binding.Generation || command.OwnerID != binding.OwnerID {
		return ErrConflict
	}
	view.AuthorizationID, view.CommandID, view.NativeOutcome = intent.Scope.AuthorizationID, command.ID, "unknown"
	if command.State == "unknown" && command.Observed.Outcome == "not_sent" && binding.CleanupStopped &&
		scopedStop(command.Stop, nativeCall(binding, command), intent.NativeID) {
		view.NativeOutcome = "not_sent"
	}
	if command.State != "completed" || command.Observed.Outcome != "confirmed" || command.Observed.ID != intent.NativeID ||
		command.Observed.Effective != binding.Config || binding.NativeID != intent.NativeID {
		return nil
	}
	view.NativeOutcome = "confirmed"
	if binding.State == "released" {
		var release BindingCommand
		if err := tx.Get(kindBindingCommand, binding.CommandID, &release); err != nil {
			return err
		}
		if release.Operation == "release" && release.State == "completed" && release.BindingID == binding.ID &&
			release.Generation == command.Generation && release.OwnerID == command.OwnerID && release.Stop.SessionClosed &&
			binding.CleanupStopped && scopedStop(release.Stop, nativeCall(binding, release), intent.NativeID) {
			view.ReleaseID = release.ID
		}
	}
	return nil
}
