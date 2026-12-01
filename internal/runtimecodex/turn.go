package runtimecodex

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"coordica/internal/agent/appserver"
	"coordica/internal/runtime"
)

const terminalTurnTimeout = 30 * time.Second

// RunText submits one turn on the binding producer's existing native thread.
// A definite native verdict can be returned independently of process cleanup.
func (p *Port) RunText(ctx context.Context, binding runtime.Binding, text string) (result runtime.TerminalTurn, err error) {
	if !validTurnText(text) || binding.Config.Target.Effort == "" {
		return unknownTurn(""), runtime.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, terminalTurnTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return unknownTurn(""), err
	}
	p.mu.Lock()
	if !p.readyBinding(binding) {
		p.mu.Unlock()
		return unknownTurn(""), runtime.ErrConflict
	}
	slot := p.slot
	attempt, err := slot.turns.begin(slot.id.Value)
	p.mu.Unlock()
	if err != nil {
		return unknownTurn(""), err
	}
	defer func() { slot.turns.retire(attempt, result.Status == "unknown") }()
	turn, startErr := slot.thread.StartText(ctx, text, binding.Config.Target.Effort)
	if err := slot.drainQueuedEvents(ctx); err != nil {
		return unknownTurn(turn.ID()), errors.Join(runtime.ErrOutcomeUnknown, err)
	}
	if startErr != nil {
		var rejection *appserver.RPCError
		if errors.As(startErr, &rejection) && slot.turns.canReject(attempt) {
			return runtime.TerminalTurn{Status: "rejected"}, nil
		}
		return unknownTurn(""), runtime.ErrOutcomeUnknown
	}
	if turn.ThreadID() != binding.NativeID.Value || !slot.turns.bind(attempt, turn.ID(), turn.InitialStatus()) {
		return unknownTurn(""), runtime.ErrOutcomeUnknown
	}
	select {
	case <-attempt.settled:
	case <-ctx.Done():
		return unknownTurn(turn.ID()), errors.Join(runtime.ErrOutcomeUnknown, ctx.Err())
	}
	if err := slot.drainQueuedEvents(ctx); err != nil {
		return unknownTurn(turn.ID()), errors.Join(runtime.ErrOutcomeUnknown, err)
	}
	result = slot.turns.result(attempt)
	p.mu.Lock()
	current := p.readyBinding(binding)
	p.mu.Unlock()
	if !current || result.Status == "unknown" {
		return unknownTurn(turn.ID()), runtime.ErrOutcomeUnknown
	}
	return result, nil
}

func validTurnText(text string) bool {
	return text != "" && len(text) <= runtime.MaxTurnTextBytes && utf8.ValidString(text)
}

func unknownTurn(id string) runtime.TerminalTurn {
	return runtime.TerminalTurn{NativeTurnID: id, Status: "unknown"}
}

// One reader routes both startup and turn observations. The drain fence
// includes frames already queued by the ordered app-server receiver.
func (s *bindingSlot) drain(events <-chan appserver.Frame) {
	defer close(s.drainDone)
	defer s.startup.end()
	defer s.turns.end()
	for {
		select {
		case frame, ok := <-events:
			if !ok {
				return
			}
			s.observe(frame)
		case done := <-s.drainFence:
			for range len(events) {
				s.observe(<-events)
			}
			close(done)
		}
	}
}

func (s *bindingSlot) observe(frame appserver.Frame) {
	if id := startedThreadID(frame); id != "" {
		s.startup.observe(id)
	}
	if signal, ok := readTurnSignal(frame); ok {
		s.turns.observe(signal)
	}
}

func (s *bindingSlot) drainQueuedEvents(ctx context.Context) error {
	done := make(chan struct{})
	select {
	case s.drainFence <- done:
	case <-s.drainDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
