package acpclient

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"
	"unicode/utf8"

	"coordica/internal/jsoninput"
	"coordica/internal/process"
)

const promptTimeout = 5 * time.Minute // Client operation cap, not an ACP/Task limit.
const maxPromptTextBytes = 64 << 10

var ErrSessionBusy = errors.New("ACP session already has an in-flight operation")
var ErrPromptBusy = ErrSessionBusy // Retained for existing Prompt callers.
var ErrInvalidPrompt = errors.New("invalid ACP explicit text prompt")

// PromptResult is a correlated native terminal claim, never output text, a
// business-success judgement, an immediate ACK or a native Turn ID.
type PromptResult struct {
	LocalRequestID uint64
	Evidence       string
	StopReason     string
}

type PromptError struct {
	Cause   error
	Process process.Result
}

func (e *PromptError) Error() string { return "ACP prompt failed: " + e.Cause.Error() }
func (e *PromptError) Unwrap() error { return e.Cause }

type promptReply struct {
	result PromptResult
	err    error
}
type pendingPrompt struct {
	id                   uint64
	replies              chan promptReply
	writeDone            chan struct{}
	received, ready      bool
	reply                promptReply // protected by Peer.mu, retained through close/select races.
	cancelWriteDone      chan struct{}
	cancelAttempted      bool          // A write may have emitted bytes even when it returns an error.
	cancelSent           chan struct{} // Closed only after the notification write finishes or is suppressed.
	cancellation         <-chan struct{}
	permissionUnresolved bool
	answer               *promptAnswer
}

// PromptText sends one explicit text input and waits for its full terminal
// response, bounded by the shorter caller deadline or this client's five-minute
// cap. No Task context is fetched and there is no authentication/tool fallback.
func (s Session) PromptText(ctx context.Context, text string) (PromptResult, error) {
	return s.PromptTextWithCancel(ctx, text, nil)
}

// PromptTextWithCancel accepts an invocation-owned native cancellation signal.
// A signal only requests session/cancel; this call still waits for the original
// prompt response. Context cancellation retains its close/unknown semantics.
func (s Session) PromptTextWithCancel(ctx context.Context, text string, cancellation <-chan struct{}) (PromptResult, error) {
	return s.promptText(ctx, text, cancellation, nil)
}

func validPromptText(text string) bool {
	return text != "" && len(text) <= maxPromptTextBytes && utf8.ValidString(text)
}

func encodeTextPrompt(id uint64, sessionID, text string) []byte {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/prompt",
		"params": map[string]any{"sessionId": sessionID, "prompt": []map[string]string{{"type": "text", "text": text}}}})
	return raw
}

func (s Session) promptText(ctx context.Context, text string, cancellation <-chan struct{}, answer *promptAnswer) (PromptResult, error) {
	if ctx == nil || !validPromptText(text) {
		return PromptResult{}, ErrInvalidPrompt
	}
	if err := ctx.Err(); err != nil {
		return PromptResult{}, err
	}
	select {
	case <-cancellation:
		return PromptResult{}, context.Canceled
	default:
	}
	if _, err := s.capture(); err != nil {
		return PromptResult{}, err
	}
	p := s.peer
	p.mu.Lock()
	if p.err != nil {
		p.mu.Unlock()
		return PromptResult{}, ErrDisconnected
	}
	if p.prompt != nil || p.configCall != nil || p.closeCall != nil {
		p.mu.Unlock()
		return PromptResult{}, ErrPromptBusy
	}
	if answer != nil && answer.releaseUpdates && (p.lastRequestID >= 3 || !p.updates.unused()) {
		p.mu.Unlock()
		return PromptResult{}, ErrOutcomeUnknown
	}
	id := p.lastRequestID + 1
	if id < 3 {
		id = 3
	}
	if p.lastRequestID >= math.MaxInt64 {
		p.mu.Unlock()
		return PromptResult{}, ErrProtocol
	}
	raw := encodeTextPrompt(id, s.id, text)
	if len(raw) > maxFrameBytes {
		p.mu.Unlock()
		return PromptResult{}, ErrInvalidPrompt
	}
	pending := &pendingPrompt{id: id, replies: make(chan promptReply, 1), writeDone: make(chan struct{}), cancellation: cancellation, answer: answer}
	p.prompt, p.lastRequestID = pending, id
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if p.prompt == pending {
			p.retirePermissionScopeLocked(pending)
			p.prompt = nil
		}
		p.mu.Unlock()
	}()
	go func() {
		defer close(pending.writeDone)
		if err := p.process.Write(append(raw, '\n')); err != nil {
			p.updates.fault("prompt_write_failed")
			p.fail(errors.Join(ErrOutcomeUnknown, err))
		}
	}()
	op, cancel := context.WithTimeout(ctx, promptTimeout)
	defer cancel()
	reply := s.waitPromptReply(op, pending, cancellation)
	if reply.result.Evidence == "rpc_terminal" || isRPCRejection(reply.err) {
		if p.waitPromptWriters(op, pending) && p.Err() == nil {
			if p.promptPermissionsUnresolved(pending) {
				return p.unresolvedPromptPermissions(reply)
			}
			if p.cancelWasAttempted(pending) && reply.result.StopReason != "cancelled" {
				return p.unconfirmedPromptCancel(reply)
			}
			if answer != nil && reply.result.StopReason == "end_turn" {
				return reply.result, p.checkPromptAnswer(answer)
			}
			return reply.result, reply.err
		}
	}
	p.updates.fault("prompt_connection_failed")
	status, stopErr := p.Close()
	// Decode may have completed while cancellation/EOF selected another arm.
	// Preserve that known terminal/rejection separately from failed transport.
	latest := p.promptFailure(pending, reply.err)
	if latest.result.Evidence == "rpc_terminal" || isRPCRejection(latest.err) {
		cause := error(ErrDisconnected)
		if p.promptPermissionsUnresolved(pending) {
			cause = errors.Join(cause, ErrPermissionUnresolved)
		}
		if p.cancelWasAttempted(pending) && latest.result.StopReason != "cancelled" {
			cause = errors.Join(cause, ErrCancelUnconfirmed)
		}
		return latest.result, errors.Join(latest.err, &PromptError{Cause: cause, Process: status})
	}
	cause := errors.Join(ErrOutcomeUnknown, reply.err)
	if !status.TreeStopped {
		cause = errors.Join(cause, stopErr, process.ErrTreeNotStopped)
	}
	return PromptResult{}, &PromptError{Cause: cause, Process: status}
}

func isRPCRejection(err error) bool { var rpc *RPCError; return errors.As(err, &rpc) }

func (p *Peer) promptFailure(pending *pendingPrompt, cause error) promptReply {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pending.ready {
		return pending.reply
	}
	return promptReply{err: errors.Join(ErrOutcomeUnknown, cause)}
}

func (p *Peer) receivePrompt(id uint64, result, rpc []byte, hasError bool) error {
	p.mu.Lock()
	pending := p.prompt
	if pending == nil || pending.id != id || pending.received {
		p.mu.Unlock()
		return ErrProtocol
	}
	pending.received = true
	p.invalidatePermissionsLocked(pending)
	p.mu.Unlock()
	var reply promptReply
	if hasError {
		values, err := object(rpc)
		if err != nil || jsoninput.Required(rpc, "code", "message") != nil {
			return ErrProtocol
		}
		var rejection RPCError
		if decode(values, "code", &rejection.Code, true) != nil || decode(values, "message", &rejection.Message, true) != nil {
			return ErrProtocol
		}
		rejection.Data = append(json.RawMessage(nil), values["data"]...)
		reply.err = &rejection
	} else {
		values, err := object(result)
		if err != nil {
			return err
		}
		var reason string
		if decode(values, "stopReason", &reason, true) != nil {
			return ErrProtocol
		}
		switch reason {
		case "end_turn", "max_tokens", "max_turn_requests", "refusal", "cancelled":
		default:
			return ErrProtocol
		}
		reply.result = PromptResult{LocalRequestID: id, Evidence: "rpc_terminal", StopReason: reason}
	}
	p.mu.Lock()
	pending.ready, pending.reply = true, reply
	p.mu.Unlock()
	pending.replies <- reply
	return nil
}
