package runtimedsh

import (
	"context"

	"coordica/internal/runtime"
)

var _ runtime.TurnPort = (*Port)(nil)

// RunText submits one explicit prompt on the exact owned ACP process. ACP v1
// correlates its response to a connection-local request and supplies no native
// Turn ID. The ledger commits the terminal result under the binding generation.
func (p *Port) RunText(ctx context.Context, binding runtime.Binding, text string) (runtime.TerminalTurn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	slot := p.slot
	if p.closed || slot == nil || !slot.ready || slot.turnStarted || slot.stopCommand != "" ||
		!slot.matchesTurn(binding) || p.native.verify() != nil {
		return runtime.TerminalTurn{}, runtime.ErrConflict
	}
	if p.beforePrompt != nil {
		if err := p.beforePrompt(ctx, binding); err != nil {
			return runtime.TerminalTurn{}, err
		}
		if ctx.Err() != nil || p.native.verify() != nil {
			return runtime.TerminalTurn{}, runtime.ErrConflict
		}
	}
	slot.turnStarted = true
	result, answer, err := slot.session.PromptTextAnswerAndReleaseUpdates(ctx, text)
	if err != nil || result.Evidence != "rpc_terminal" || result.LocalRequestID == 0 || p.native.verify() != nil {
		return runtime.TerminalTurn{}, runtime.ErrOutcomeUnknown
	}
	terminal := runtime.TerminalTurn{NativeRequestID: result.LocalRequestID}
	switch result.StopReason {
	case "end_turn":
		terminal.Status, terminal.Text = "completed", answer
	case "cancelled":
		terminal.Status = "interrupted"
	case "max_tokens", "max_turn_requests", "refusal":
		terminal.Status = "failed"
	default:
		return runtime.TerminalTurn{}, runtime.ErrOutcomeUnknown
	}
	return terminal, nil
}

func (s *bindingSlot) matchesTurn(binding runtime.Binding) bool {
	return binding.State == "ready" && binding.Outcome == "confirmed" && binding.NativeID == s.observed &&
		s.call == (runtime.NativeCreate{BindingID: binding.ID, CommandID: binding.CommandID, OwnerID: binding.OwnerID,
			Generation: binding.Generation, TaskID: binding.TaskID, RunID: binding.RunID, RunGeneration: binding.RunGeneration,
			Config: binding.Config})
}
