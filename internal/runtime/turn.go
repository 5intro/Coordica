package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"coordica/internal/domain"
	"coordica/internal/store"
)

const MaxTurnTextBytes = 64 << 10
const kindTurnResult = "runtime.turn-result"

var (
	ErrTurnRejected    = errors.New("runtime native turn was rejected")
	ErrTurnFailed      = errors.New("runtime native turn failed")
	ErrTurnInterrupted = errors.New("runtime native turn was interrupted")
)

type TurnRunRequest struct {
	BindingID       string `json:"binding_id"`
	Text            string `json:"text"`
	Generation      int64  `json:"binding_generation"`
	ExpectedVersion int64  `json:"expected_version"`
	Ordinal         int    `json:"ordinal"`
}

type TerminalTurn struct {
	NativeRequestID uint64 `json:"native_request_id,omitempty"`
	NativeTurnID    string `json:"native_turn_id"`
	Status          string `json:"status"`
	Text            string `json:"text"`
}

type TurnResult struct {
	TaskID            string          `json:"task_id"`
	RunID             string          `json:"run_id"`
	BindingID         string          `json:"binding_id"`
	RunGeneration     int64           `json:"run_generation"`
	BindingGeneration int64           `json:"binding_generation"`
	OpenCommandID     string          `json:"open_command_id,omitempty"`
	ReleaseCommandID  string          `json:"release_command_id,omitempty"`
	NativeRequestID   uint64          `json:"native_request_id,omitempty"`
	NativeID          NativeSessionID `json:"native_id"`
	NativeTurnID      string          `json:"native_turn_id"`
	Ordinal           int             `json:"ordinal"`
	InputSHA256       string          `json:"input_sha256,omitempty"`
	Status            string          `json:"status"`
	Text              string          `json:"text"`
}

// TurnPort acts only on the supplied, owned binding. A nil error reports a
// terminal fact or an explicit rejection. The port serializes with Stop.
type TurnPort interface {
	RunText(context.Context, Binding, string) (TerminalTurn, error)
}

func turnResultKey(bindingID string, ordinal int) string {
	return compound(bindingID, strconv.Itoa(ordinal))
}

func validTurnText(text string) bool {
	return len(text) <= MaxTurnTextBytes && utf8.ValidString(text) && strings.TrimSpace(text) != ""
}

func (p *BindingProducer) turnBinding(tx *store.Tx, credential Credential, request TurnRunRequest) (Binding, Run, error) {
	grant, err := authorize(tx, credential, StartTurn)
	if err != nil {
		return Binding{}, Run{}, err
	}
	binding, task, run, err := bindingFor(tx, grant, request.BindingID, true)
	if err != nil {
		return Binding{}, Run{}, err
	}
	if err := liveBinding(grant, task, run); err != nil {
		return Binding{}, Run{}, err
	}
	if binding.OwnerID != p.owner || binding.Config != p.config || binding.Version != request.ExpectedVersion ||
		binding.Generation != request.Generation || binding.State != "ready" || binding.Outcome != "confirmed" ||
		task.RunGeneration != run.Generation || run.NativeDisposition != "session_bound" ||
		!validNative(binding.NativeID, binding.Config.Target.Harness) {
		return Binding{}, Run{}, ErrConflict
	}
	return binding, run, nil
}

func (p *BindingProducer) claimTurn(ctx context.Context, credential Credential, request TurnRunRequest, dispatch *domain.DSHDispatchClaim) (Binding, int64, TurnResult, error) {
	var binding Binding
	var run Run
	var claim TurnResult
	err := p.ledger.db.Update(ctx, func(tx *store.Tx) error {
		var err error
		binding, run, err = p.turnBinding(tx, credential, request)
		if err != nil {
			return err
		}
		if p.reviews != nil {
			if err := commandAuthority(tx, credential, binding); err != nil {
				return err
			}
		}
		claim = TurnResult{TaskID: binding.TaskID, RunID: binding.RunID, BindingID: binding.ID,
			RunGeneration: binding.RunGeneration, BindingGeneration: binding.Generation,
			NativeID: binding.NativeID, Ordinal: request.Ordinal, Status: "pending"}
		if resumableBindingConfig(binding.Config) {
			ordinal, err := dshTurnOrdinal(tx, binding, request, dispatch)
			if err != nil {
				return err
			}
			if request.Ordinal != ordinal {
				return ErrConflict
			}
			if ordinal == 2 {
				sum := sha256.Sum256([]byte(request.Text))
				claim.InputSHA256 = hex.EncodeToString(sum[:])
			}
			claim.OpenCommandID = binding.CommandID
			if err := checkDshTurnScope(tx, binding, request.Ordinal, claim); err != nil {
				return err
			}
		} else if request.Ordinal == 2 {
			var previous TurnResult
			err = tx.Get(kindTurnResult, turnResultKey(binding.ID, 1), &previous)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if err != nil || !sameTurnScope(previous, binding, 1) || previous.Status != "completed" || !identifier(previous.NativeTurnID, 512) {
				return ErrConflict
			}
		}
		key := turnResultKey(binding.ID, request.Ordinal)
		if err := putNew(tx, kindTurnResult, key, claim); err != nil {
			return err
		}
		return audit(tx, binding.PrincipalID, "turn.claimed", key)
	})
	return binding, run.Version, claim, err
}

// RunTextTurn claims an exact ordinal before native I/O and never replays a
// pending or terminal claim. Only a durably completed first turn admits a second.
func (p *BindingProducer) RunTextTurn(ctx context.Context, credential Credential, request TurnRunRequest) (TurnResult, error) {
	if p != nil && p.reviews != nil {
		return TurnResult{}, ErrForbidden
	}
	return p.runTextTurn(ctx, credential, request, nil)
}

// RunAssignedDSHFollowup can use only the exact native open command created
// for this dispatch. The ordinary CLI and the resume-only path cannot call
// the second turn on an assigned binding.
func (p *BindingProducer) RunAssignedDSHFollowup(ctx context.Context, credential Credential, request TurnRunRequest, dispatch domain.DSHDispatchClaim) (TurnResult, error) {
	if p == nil || !isAssignedDSH(p.config) || request.Ordinal != 2 || dispatch.DispatchID == "" {
		return TurnResult{}, ErrForbidden
	}
	return p.runTextTurn(ctx, credential, request, &dispatch)
}

func (p *BindingProducer) runTextTurn(ctx context.Context, credential Credential, request TurnRunRequest, dispatch *domain.DSHDispatchClaim) (TurnResult, error) {
	if p == nil || !identifier(request.BindingID, 128) || request.Generation <= 0 || request.ExpectedVersion <= 0 ||
		(request.Ordinal != 1 && request.Ordinal != 2) || !validTurnText(request.Text) {
		return TurnResult{}, ErrInvalid
	}
	port, ok := p.port.(TurnPort)
	if !ok && p.reviews == nil {
		return TurnResult{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return TurnResult{}, err
	}
	binding, runVersion, claim, err := p.claimTurn(ctx, credential, request, dispatch)
	if err != nil {
		return TurnResult{}, err
	}
	var terminal TerminalTurn
	if err = ctx.Err(); err == nil {
		if p.reviews != nil {
			terminal, err = p.reviews.execute(ctx, credential, binding, runVersion, claim, request.Text)
		} else {
			terminal, err = port.RunText(ctx, binding, request.Text)
		}
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rpcCleanupTimeout)
	defer cancel()
	return p.finishTurn(finishCtx, credential, binding, runVersion, claim, observeTurn(claim, terminal, err))
}

func observeTurn(claim TurnResult, terminal TerminalTurn, err error) TurnResult {
	claim.Status = "unknown"
	dsh := claim.OpenCommandID != ""
	if dsh {
		if terminal.NativeTurnID != "" || err != nil || terminal.NativeRequestID < 3 {
			return claim
		}
		claim.NativeRequestID = terminal.NativeRequestID
	} else {
		if identifier(terminal.NativeTurnID, 512) {
			claim.NativeTurnID = terminal.NativeTurnID
		}
		if err != nil {
			return claim
		}
	}
	if terminal.Status == "rejected" && terminal.NativeTurnID == "" && terminal.Text == "" {
		claim.Status = "rejected"
		return claim
	}
	if !dsh && claim.NativeTurnID == "" {
		return claim
	}
	switch terminal.Status {
	case "completed":
		if !validTurnText(terminal.Text) {
			return claim
		}
		claim.Text = terminal.Text
	case "failed", "interrupted":
	default:
		return claim
	}
	claim.Status = terminal.Status
	return claim
}

func (p *BindingProducer) finishTurn(ctx context.Context, credential Credential, binding Binding, runVersion int64,
	claim, result TurnResult) (TurnResult, error) {
	request := TurnRunRequest{BindingID: binding.ID, Generation: binding.Generation, ExpectedVersion: binding.Version}
	var fenceErr error
	err := p.ledger.db.Update(ctx, func(tx *store.Tx) error {
		key := turnResultKey(binding.ID, claim.Ordinal)
		var stored TurnResult
		if err := tx.Get(kindTurnResult, key, &stored); err != nil || stored != claim {
			return ErrConflict
		}
		current, run, err := p.turnBinding(tx, credential, request)
		if errors.Is(err, ErrForbidden) {
			fenceErr = ErrForbidden
		} else if err != nil || current != binding || run.Version != runVersion {
			fenceErr = ErrConflict
		}
		if fenceErr == nil && claim.Ordinal == 2 && result.NativeTurnID != "" {
			var previous TurnResult
			err = tx.Get(kindTurnResult, turnResultKey(binding.ID, 1), &previous)
			if err != nil || !sameTurnScope(previous, binding, 1) || previous.Status != "completed" || previous.NativeTurnID == result.NativeTurnID {
				fenceErr = ErrConflict
			}
		}
		if fenceErr != nil {
			result = claim
			result.Status = "unknown"
		}
		if err := tx.Put(kindTurnResult, key, result); err != nil {
			return err
		}
		return audit(tx, binding.PrincipalID, "turn.finished", key)
	})
	if err != nil || fenceErr != nil {
		return TurnResult{}, errors.Join(ErrOutcomeUnknown, fenceErr)
	}
	switch result.Status {
	case "completed":
		return result, nil
	case "rejected":
		return result, ErrTurnRejected
	case "failed":
		return result, ErrTurnFailed
	case "interrupted":
		return result, ErrTurnInterrupted
	default:
		return result, ErrOutcomeUnknown
	}
}

func sameTurnScope(result TurnResult, binding Binding, ordinal int) bool {
	return result.TaskID == binding.TaskID && result.RunID == binding.RunID && result.BindingID == binding.ID &&
		result.RunGeneration == binding.RunGeneration && result.BindingGeneration == binding.Generation &&
		result.NativeID == binding.NativeID && result.Ordinal == ordinal
}

// Release checks the durable claims in the same transaction that changes the
// binding state. A pending claim still owns the native operation.
func requireIdleTurns(tx *store.Tx, binding Binding) error {
	if resumableBindingConfig(binding.Config) {
		turns, err := readDshTurnResults(tx, binding)
		if err != nil {
			return err
		}
		for _, result := range turns {
			if result.Status == "pending" {
				return ErrConflict
			}
		}
		return nil
	}
	for ordinal := 1; ordinal <= 2; ordinal++ {
		var result TurnResult
		err := tx.Get(kindTurnResult, turnResultKey(binding.ID, ordinal), &result)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sameTurnScope(result, binding, ordinal) || result.Status == "pending" {
			return ErrConflict
		}
	}
	return nil
}

// ReadTurnResults returns durable receipts in ordinal order. DSH receipts
// retain their original generation across a confirmed resume.
func (l *Ledger) ReadTurnResults(ctx context.Context, credential Credential, bindingID string) ([]TurnResult, error) {
	_, results, err := l.ReadBindingResults(ctx, credential, bindingID)
	return results, err
}

// ReadBindingResults reads the authorized binding and its turn receipts in one
// snapshot. Host callers can verify the recorded target before projecting it.
func (l *Ledger) ReadBindingResults(ctx context.Context, credential Credential, bindingID string) (Binding, []TurnResult, error) {
	if l == nil || l.db == nil || !identifier(bindingID, 128) {
		return Binding{}, nil, ErrInvalid
	}
	var binding Binding
	var results []TurnResult
	err := l.db.View(ctx, func(tx *store.Tx) error {
		grant, err := authorize(tx, credential, Read)
		if err != nil {
			return err
		}
		binding, _, _, err = bindingFor(tx, grant, bindingID, false)
		if err != nil {
			return err
		}
		results, err = readTurnResults(tx, binding)
		return err
	})
	if err != nil {
		return Binding{}, nil, err
	}
	return binding, results, nil
}

func readTurnResults(tx *store.Tx, binding Binding) ([]TurnResult, error) {
	if resumableBindingConfig(binding.Config) {
		return readDshTurnResults(tx, binding)
	}
	results := make([]TurnResult, 0, 2)
	for ordinal := 1; ordinal <= 2; ordinal++ {
		var result TurnResult
		if err := tx.Get(kindTurnResult, turnResultKey(binding.ID, ordinal), &result); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				break
			}
			return nil, err
		}
		if !sameTurnScope(result, binding, ordinal) {
			return nil, ErrConflict
		}
		results = append(results, result)
	}
	return results, nil
}
