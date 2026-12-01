package acpclient

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"coordica/internal/jsoninput"
	"coordica/internal/process"
)

var ErrOrderlyCloseUnconfirmed = errors.New("ACP orderly session close is unconfirmed")

const orderlyCloseTimeout = 10 * time.Second

type pendingClose struct {
	id        uint64
	reply     chan error
	writeDone chan struct{}
	received  bool // protected by Peer.mu
}

// CloseOrderly uses one advertised session/close on this idle, owned session.
// A nil error certifies the correlated response, stdin EOF and clean natural
// exit of the managed process tree. Forced cleanup can return stop evidence
// with an error, which does not certify an orderly session close.
func (s Session) CloseOrderly(ctx context.Context) (process.Result, error) {
	if ctx == nil {
		return process.Result{}, ErrProtocol
	}
	if err := ctx.Err(); err != nil {
		return process.Result{}, err
	}
	if _, err := s.capture(); err != nil {
		return process.Result{}, err
	}
	p := s.peer
	call, err := p.claimClose(ctx)
	if err != nil {
		return process.Result{}, err
	}
	p.updates.stopping()
	raw, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": call.id, "method": "session/close",
		"params": map[string]string{"sessionId": s.id},
	})
	go func() {
		defer close(call.writeDone)
		if err := p.process.Write(append(raw, '\n')); err != nil {
			p.updates.fault("close_write_failed")
			p.fail(errors.Join(ErrOutcomeUnknown, err))
		}
	}()
	op, cancel := context.WithTimeout(ctx, orderlyCloseTimeout)
	defer cancel()
	if err := p.waitOrderlyClose(op, call); err != nil {
		status, stopErr := p.Close()
		return status, errors.Join(ErrOrderlyCloseUnconfirmed, err, stopErr)
	}
	return p.result, nil
}

func (p *Peer) claimClose(ctx context.Context) (*pendingClose, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return nil, ErrDisconnected
	}
	if !p.info.AgentCapabilities.Session.Close {
		return nil, ErrUnsupported
	}
	if p.prompt != nil || p.configCall != nil || p.closeCall != nil {
		return nil, ErrSessionBusy
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.lastRequestID >= math.MaxInt64 {
		return nil, ErrProtocol
	}
	id := max(p.lastRequestID+1, 3)
	call := &pendingClose{id: id, reply: make(chan error, 1), writeDone: make(chan struct{})}
	p.closeCall, p.lastRequestID = call, id
	return call, nil
}

func (p *Peer) waitOrderlyClose(ctx context.Context, call *pendingClose) error {
	select {
	case err := <-call.reply:
		if err != nil {
			return err
		}
	case <-p.failed:
		return errors.Join(ErrOutcomeUnknown, p.Err())
	case <-ctx.Done():
		return errors.Join(ErrOutcomeUnknown, ctx.Err())
	}
	select {
	case <-call.writeDone:
		if err := p.Err(); err != nil {
			return err
		}
	case <-p.failed:
		return p.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := p.process.CloseInput(); err != nil {
		return err
	}
	select {
	case <-p.done:
		if p.waitErr == nil && errors.Is(p.Err(), ErrDisconnected) && p.result.ExitCode == 0 && p.result.TreeExitedNaturally {
			return nil
		}
		return errors.Join(errors.New("ACP peer did not exit cleanly"), p.waitErr, p.Err())
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Peer) receiveClose(id uint64, result, rpc []byte, hasError bool) error {
	p.mu.Lock()
	call := p.closeCall
	if call == nil || call.id != id || call.received {
		p.mu.Unlock()
		return ErrProtocol
	}
	call.received = true
	p.mu.Unlock()
	if hasError {
		fields, err := object(rpc)
		if err != nil || jsoninput.Required(rpc, "code", "message") != nil {
			return ErrProtocol
		}
		var rejection RPCError
		if decode(fields, "code", &rejection.Code, true) != nil || decode(fields, "message", &rejection.Message, true) != nil {
			return ErrProtocol
		}
		rejection.Data = append(json.RawMessage(nil), fields["data"]...)
		call.reply <- &rejection
		return nil
	}
	fields, err := object(result)
	// object validates optional ACP metadata. It has no close semantics.
	delete(fields, "_meta")
	if err != nil || len(fields) != 0 {
		return ErrProtocol
	}
	call.reply <- nil
	return nil
}
