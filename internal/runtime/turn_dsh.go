package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// NextDshTurn previews the ordinal for an explicit prompt after resuming a
// released binding. Resume and RunTextTurn still make their own durable claims.
func (l *Ledger) NextDshTurn(ctx context.Context, credential Credential, bindingID string) (int, error) {
	if l == nil || l.db == nil || !identifier(bindingID, 128) {
		return 0, ErrInvalid
	}
	var ordinal int
	err := l.db.View(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, StartTurn)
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
		if !resumableBindingConfig(binding.Config) || binding.State != "released" || binding.Generation == math.MaxInt64 {
			return ErrConflict
		}
		ordinal, err = nextDshTurn(tx, binding, binding.Generation+1)
		return err
	})
	return ordinal, err
}

func nextDshTurn(tx *store.Tx, binding Binding, generation int64) (int, error) {
	// The original Center assignment covers its first turn. Its separate
	// one-use resume authorization only reopens and closes the native session.
	if generation > 1 && isAssignedDSH(binding.Config) {
		return 0, ErrForbidden
	}
	return nextReleasedOrdinal(tx, binding, generation)
}

func dshTurnOrdinal(tx *store.Tx, binding Binding, request TurnRunRequest, ref *domain.DSHDispatchClaim) (int, error) {
	if ref == nil {
		return nextDshTurn(tx, binding, binding.Generation)
	}
	var intent dshAssignedResumeIntent
	if err := tx.Get(kindDSHAssignedResume, binding.ID, &intent); err != nil {
		return 0, err
	}
	sum := sha256.Sum256([]byte(request.Text))
	if !isAssignedDSH(binding.Config) || ref.TargetGeneration != 2 || binding.Generation != ref.TargetGeneration || ref.Evidence.Scope.BindingID != binding.ID ||
		intent.Generation != binding.Generation || intent.CommandID != binding.CommandID || intent.NativeID != binding.NativeID ||
		intent.Scope.Dispatch != *ref || intent.Scope.DispatchUntilMS <= time.Now().UnixMilli() || ref.InputSHA256 != hex.EncodeToString(sum[:]) {
		return 0, ErrForbidden
	}
	return nextReleasedOrdinal(tx, binding, binding.Generation)
}

func nextReleasedOrdinal(tx *store.Tx, binding Binding, generation int64) (int, error) {
	if err := dshTurnIdentity(tx, binding); err != nil {
		return 0, err
	}
	results, err := readDshTurnResults(tx, binding)
	if err != nil {
		return 0, err
	}
	if len(results) == 0 {
		return 1, nil
	}
	prior := results[0]
	if len(results) == 1 && prior.Status == "completed" && prior.ReleaseCommandID != "" && prior.BindingGeneration < generation {
		return 2, nil
	}
	return 0, ErrConflict
}

func dshTurnIdentity(tx *store.Tx, binding Binding) error {
	var owner string
	if !validNative(binding.NativeID, "dsh") ||
		tx.Get(kindBindingNative, bindingNativeKey(binding.Config, binding.NativeID), &owner) != nil || owner != binding.ID {
		return ErrConflict
	}
	return nil
}

// The original create/resume command authenticates the owning generation of
// the turn. A result retained across a resume also needs its own release.
func readDshTurnResults(tx *store.Tx, binding Binding) ([]TurnResult, error) {
	results := make([]TurnResult, 0, 2)
	for ordinal := 1; ordinal <= 2; ordinal++ {
		var result TurnResult
		err := tx.Get(kindTurnResult, turnResultKey(binding.ID, ordinal), &result)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := checkDshTurnScope(tx, binding, ordinal, result); err != nil {
			return nil, err
		}
		if ordinal == 2 && (len(results) != 1 || results[0].Status != "completed" ||
			results[0].ReleaseCommandID == "" || results[0].BindingGeneration >= result.BindingGeneration) {
			return nil, ErrConflict
		}
		results = append(results, result)
	}
	if len(results) > 0 {
		if err := dshTurnIdentity(tx, binding); err != nil {
			return nil, err
		}
	}
	return results, nil
}

func checkDshTurnScope(tx *store.Tx, binding Binding, ordinal int, result TurnResult) error {
	scope := binding
	scope.Generation = result.BindingGeneration
	if !sameTurnScope(result, scope, ordinal) || result.BindingGeneration <= 0 ||
		result.BindingGeneration > binding.Generation || result.NativeTurnID != "" ||
		(result.Status == "completed" && (!validTurnText(result.Text) || result.NativeRequestID < 3)) {
		return ErrConflict
	}
	var opened BindingCommand
	if tx.Get(kindBindingCommand, result.OpenCommandID, &opened) != nil ||
		opened.ID != result.OpenCommandID || opened.BindingID != binding.ID ||
		opened.Generation != result.BindingGeneration || opened.OwnerID == "" ||
		(opened.Operation != "create" && opened.Operation != "resume") || opened.State != "completed" ||
		opened.Observed.Outcome != "confirmed" || opened.Observed.ID != binding.NativeID || opened.Observed.Effective != binding.Config {
		return ErrConflict
	}
	if result.BindingGeneration == binding.Generation && opened.OwnerID != binding.OwnerID {
		return ErrConflict
	}
	if result.ReleaseCommandID == "" {
		if result.BindingGeneration < binding.Generation {
			return ErrConflict
		}
		return nil
	}
	var release BindingCommand
	if tx.Get(kindBindingCommand, result.ReleaseCommandID, &release) != nil ||
		release.ID != result.ReleaseCommandID || release.BindingID != binding.ID ||
		release.Generation != result.BindingGeneration || release.OwnerID != opened.OwnerID ||
		release.State != "completed" || release.Operation != "release" || !release.Stop.SessionClosed ||
		!scopedStop(release.Stop, nativeCall(scope, release), binding.NativeID) {
		return ErrStopUnconfirmed
	}
	return nil
}

// Link the scoped stop receipt in the release transaction. Older generation
// receipts are immutable and the native response body is left as recorded.
func linkDshTurnRelease(tx *store.Tx, binding Binding, release BindingCommand) error {
	results, err := readDshTurnResults(tx, binding)
	if err != nil {
		return err
	}
	for _, result := range results {
		if result.BindingGeneration != release.Generation {
			continue
		}
		if result.Status == "pending" || result.ReleaseCommandID != "" {
			return ErrConflict
		}
		result.ReleaseCommandID = release.ID
		return tx.Put(kindTurnResult, turnResultKey(binding.ID, result.Ordinal), result)
	}
	return nil
}
