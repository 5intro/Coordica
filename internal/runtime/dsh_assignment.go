package runtime

import (
	"context"
	"errors"
	"strings"

	"coordica/internal/store"
)

const kindDSHAssignment = "runtime.dsh-assignment"
const assignedDSHProfilePrefix = "assigned-dsh-loopback-v1:"

func isAssignedDSH(config BindingConfig) bool {
	return strings.HasPrefix(config.ProfileRef, assignedDSHProfilePrefix)
}

// DSHAssignmentOrigin is observed by the paired Runner from its initial
// Center claim. It is deliberately distinct from the local ledger's Run.
type DSHAssignmentOrigin struct {
	TaskID               string `json:"task_id"`
	RunID                string `json:"run_id"`
	NodeID               string `json:"node_id"`
	TrustScope           string `json:"trust_scope"`
	Base                 string `json:"base"`
	Model                string `json:"model"`
	RunGeneration        int64  `json:"run_generation"`
	RunVersion           int64  `json:"run_version"`
	AuthorizationVersion int64  `json:"authorization_version"`
	PolicyVersion        int64  `json:"policy_version"`
}

type dshAssignmentEvidence struct {
	Origin    DSHAssignmentOrigin
	BindingID string
}

// RecordDSHAssignment pins the binding before the first native create. The
// trusted host supplies the claim; a stopped or already used binding cannot
// be retroactively attributed to an assignment.
func (l *Ledger) RecordDSHAssignment(ctx context.Context, credential Credential, origin DSHAssignmentOrigin, bindingID string) error {
	if l == nil || l.db == nil || !identifier(origin.TaskID, 128) || !identifier(origin.RunID, 128) ||
		!identifier(origin.NodeID, 128) || !identifier(origin.TrustScope, 128) || !identifier(origin.Base, 128) || !identifier(origin.Model, 128) ||
		origin.RunGeneration < 1 || origin.RunVersion < 1 || origin.AuthorizationVersion < 1 || origin.PolicyVersion < 1 {
		return ErrInvalid
	}
	return l.db.Update(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, SessionControl)
		if err != nil {
			return err
		}
		binding, task, run, err := bindingFor(tx, grant, bindingID, true)
		if err != nil {
			return err
		}
		if err := liveBinding(grant, task, run); err != nil {
			return err
		}
		if !assignmentBindingScope(origin, binding) || binding.State != "creating" ||
			binding.Generation != 1 || binding.OwnerID != "" || run.NativeDisposition != "session_pending" {
			return ErrConflict
		}
		var command BindingCommand
		if err := tx.Get(kindBindingCommand, binding.CommandID, &command); err != nil {
			return err
		}
		if command.ID != binding.CommandID || command.BindingID != binding.ID || command.Generation != 1 ||
			command.Operation != "create" || command.State != "pending" || command.OwnerID != "" {
			return ErrConflict
		}
		return putNew(tx, kindDSHAssignment, bindingID, dshAssignmentEvidence{Origin: origin, BindingID: bindingID})
	})
}

func assignmentBindingScope(origin DSHAssignmentOrigin, binding Binding) bool {
	return binding.Config.Target.Harness == "dsh" && binding.Config.Target.NodeID == origin.NodeID &&
		binding.Config.ProfileRef == assignedDSHProfilePrefix+origin.TrustScope &&
		resumableBindingConfig(binding.Config)
}

// DSHAssignmentProof pins the original assignment and verified local ledger facts.
type DSHAssignmentProof struct {
	Origin         DSHAssignmentOrigin
	Binding        Binding
	CompletedTurns int
	Digest         string
}

// ReadDSHAssignmentEvidence reads stop and turn evidence in one ledger snapshot.
func (l *Ledger) ReadDSHAssignmentEvidence(ctx context.Context, credential Credential, bindingID string) (DSHAssignmentProof, error) {
	if l == nil || l.db == nil || !identifier(bindingID, 128) {
		return DSHAssignmentProof{}, ErrInvalid
	}
	var proof DSHAssignmentProof
	err := l.db.View(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, Read)
		if err != nil {
			return err
		}
		binding, task, run, err := bindingFor(tx, grant, bindingID, false)
		if err != nil {
			return err
		}
		if err := liveBinding(grant, task, run); err != nil {
			return err
		}
		proof, err = dshAssignmentProof(tx, binding, run)
		return err
	})
	if err != nil {
		return DSHAssignmentProof{}, err
	}
	return proof, nil
}

func dshAssignmentProof(tx *store.Tx, binding Binding, run Run) (DSHAssignmentProof, error) {
	var evidence dshAssignmentEvidence
	if err := tx.Get(kindDSHAssignment, binding.ID, &evidence); err != nil {
		return DSHAssignmentProof{}, err
	}
	if evidence.BindingID != binding.ID || !assignmentBindingScope(evidence.Origin, binding) || binding.Generation != 1 {
		return DSHAssignmentProof{}, ErrConflict
	}
	if binding.State == "unknown" || binding.State == "resuming" {
		return DSHAssignmentProof{}, ErrOutcomeUnknown
	}
	if !validNative(binding.NativeID, "dsh") {
		return DSHAssignmentProof{}, ErrConflict
	}
	var owner string
	if err := tx.Get(kindBindingNative, bindingNativeKey(binding.Config, binding.NativeID), &owner); err != nil || owner != binding.ID {
		return DSHAssignmentProof{}, errors.Join(ErrConflict, err)
	}
	if err := canClaimResume(tx, binding, run, BindingRequest{ExpectedVersion: binding.Version, Generation: binding.Generation}); err != nil {
		return DSHAssignmentProof{}, err
	}
	turns, err := readDshTurnResults(tx, binding)
	if err != nil || len(turns) != 1 {
		return DSHAssignmentProof{}, errors.Join(ErrConflict, err)
	}
	var release BindingCommand
	if err := tx.Get(kindBindingCommand, binding.CommandID, &release); err != nil {
		return DSHAssignmentProof{}, err
	}
	material := struct {
		Origin  DSHAssignmentOrigin
		Binding Binding
		Release BindingCommand
		Turn    TurnResult
	}{evidence.Origin, binding, release, turns[0]}
	return DSHAssignmentProof{Origin: evidence.Origin, Binding: binding, CompletedTurns: len(turns), Digest: digest(material)}, nil
}
