package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const kindDSHFollowupPreparation = "runtime.dsh-followup-prepared-no-send"

// This immutable preparation is tied to the first released binding. It does
// not assert that the next generation exists or that any native turn was sent.
// No sender accepts a preparation receipt as input.
type DSHFollowupPreparation struct {
	AuthorizationID  string                   `json:"authorization_id"`
	ConfirmationID   string                   `json:"confirmation_id"`
	Evidence         domain.DSHResumeEvidence `json:"evidence"`
	InputSHA256      string                   `json:"input_sha256"`
	ExpiresAtMS      int64                    `json:"expires_at_ms"`
	Ordinal          int                      `json:"ordinal"`
	TargetGeneration int64                    `json:"target_generation"`
}

func (l *Ledger) PrepareDSHFollowup(ctx context.Context, credential Credential, claimed domain.DSHResumeAuthorization, input string) error {
	f, evidence := claimed.Followup, claimed.Evidence
	hash := sha256.Sum256([]byte(input))
	if !validTurnText(input) || claimed.State != domain.DSHResumeAuthorized || f.State != domain.DSHFollowupPrepareTaken ||
		!identifier(f.ID, 128) || !identifier(claimed.ID, 128) || hex.EncodeToString(hash[:]) != f.InputSHA256 {
		return ErrInvalid
	}
	return l.db.Update(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, StartTurn)
		if err != nil {
			return err
		}
		scope := evidence.Scope
		binding, task, run, err := bindingFor(tx, grant, scope.BindingID, true)
		if err != nil {
			return err
		}
		if err := liveBinding(grant, task, run); err != nil {
			return err
		}
		proof, err := dshAssignmentProof(tx, binding, run)
		if err != nil {
			return err
		}
		origin := proof.Origin
		native := sha256.Sum256([]byte(binding.NativeID.Value))
		if evidence.LinkRevision < 1 || evidence.LocalProofDigest != proof.Digest || evidence.NativeSessionDigest != hex.EncodeToString(native[:]) ||
			claimed.TaskID != origin.TaskID || scope.RunID != origin.RunID || scope.NodeID != origin.NodeID ||
			scope.RunGeneration != origin.RunGeneration || scope.RunVersion <= origin.RunVersion || scope.TaskVersion < 1 ||
			scope.BindingGeneration != binding.Generation || scope.BindingVersion != binding.Version || f.ExpiresAtMS <= time.Now().UnixMilli() {
			return ErrConflict
		}
		receipt := DSHFollowupPreparation{AuthorizationID: claimed.ID, ConfirmationID: f.ID, Evidence: evidence,
			InputSHA256: f.InputSHA256, ExpiresAtMS: f.ExpiresAtMS, Ordinal: 2, TargetGeneration: binding.Generation + 1}
		return putNew(tx, kindDSHFollowupPreparation, turnResultKey(binding.ID, 2), receipt)
	})
}

func readDSHPreparation(tx *store.Tx, binding Binding, origin DSHAssignmentOrigin) (*DSHFollowupPreparation, error) {
	var receipt DSHFollowupPreparation
	err := tx.Get(kindDSHFollowupPreparation, turnResultKey(binding.ID, 2), &receipt)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	scope := receipt.Evidence.Scope
	if scope.BindingID != binding.ID || scope.RunID != origin.RunID || scope.NodeID != origin.NodeID ||
		scope.RunGeneration != origin.RunGeneration || scope.BindingGeneration != 1 || receipt.TargetGeneration != 2 || receipt.Ordinal != 2 {
		return nil, ErrConflict
	}
	return &receipt, nil
}
