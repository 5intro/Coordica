// Package runtimecodex connects an explicitly selected experimental binding to
// a Codex app-server peer. Its port is private host wiring.
package runtimecodex

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"coordica/internal/agent/appserver"
	"coordica/internal/runtime"
)

// Port owns at most one binding for one invocation. The host lifetime owns the
// process independently of the ledger's individual bounded operations.
type Port struct {
	lifetime context.Context
	config   runtime.BindingConfig
	native   appserver.Config

	mu     sync.Mutex
	slot   *bindingSlot
	closed bool
}

type bindingSlot struct {
	call        runtime.NativeCreate
	peer        *appserver.Peer
	thread      appserver.Thread
	id          runtime.NativeSessionID
	startup     *startupCapture
	turns       turnCapture
	drainFence  chan chan struct{}
	drainDone   chan struct{}
	ready       bool
	stopping    bool
	stopped     bool
	stopCommand string
}

var _ runtime.BindingPort = (*Port)(nil)
var _ runtime.TurnPort = (*Port)(nil)

var (
	errInitializationFailed = errors.New("Codex app-server initialization failed")
	errThreadRejected       = errors.New("Codex app-server rejected thread creation")
)

func New(lifetime context.Context, config runtime.BindingConfig, native appserver.Config) (*Port, error) {
	if lifetime == nil || config.Target.Harness != "codex" || !filepath.IsAbs(native.Executable) ||
		!filepath.IsAbs(native.Directory) || native.Env == nil {
		return nil, runtime.ErrInvalid
	}
	if config.ApprovalsReviewer != "" && !commandReviewEnabled(config, native) {
		return nil, runtime.ErrForbidden
	}
	native.Env = append([]string{}, native.Env...)
	return &Port{lifetime: lifetime, config: config, native: native}, nil
}

func (p *Port) Create(ctx context.Context, call runtime.NativeCreate) (runtime.NativeCreation, error) {
	if call.Config != p.config || call.BindingID == "" || call.CommandID == "" || call.OwnerID == "" ||
		call.Generation <= 0 || call.TaskID == "" || call.RunID == "" || call.RunGeneration <= 0 {
		return runtime.NativeCreation{Outcome: "not_sent"}, runtime.ErrForbidden
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.slot != nil {
		return runtime.NativeCreation{Outcome: "not_sent"}, runtime.ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return runtime.NativeCreation{Outcome: "not_sent"}, err
	}
	slot := &bindingSlot{call: call}
	p.slot = slot
	peer, err := appserver.OpenWithLifetime(p.lifetime, ctx, p.native)
	if err != nil {
		var failure *appserver.InitializationError
		if errors.As(err, &failure) {
			slot.stopped = failure.Process.TreeStopped
			return runtime.NativeCreation{Outcome: "not_sent"}, errInitializationFailed
		}
		// An opaque start error supplies no exact process-stop receipt.
		return runtime.NativeCreation{Outcome: "unknown"}, runtime.ErrOutcomeUnknown
	}
	slot.peer = peer
	slot.startup = newStartupCapture()
	slot.drainFence = make(chan chan struct{})
	slot.drainDone = make(chan struct{})
	go slot.drain(peer.Events())
	options := appserver.ThreadOptions{
		Model: call.Config.Target.Model, ApprovalPolicy: call.Config.ApprovalPolicy,
		Sandbox: call.Config.Sandbox, ApprovalsReviewer: call.Config.ApprovalsReviewer,
	}
	thread, reported, err := appserver.StartThread(ctx, peer, options)
	if reported.NativeThreadID != "" {
		slot.id = runtime.NativeSessionID{Harness: "codex", Value: reported.NativeThreadID}
	}
	slot.startup.bind(slot.id.Value)
	observation := runtime.NativeCreation{Outcome: "unknown", ID: slot.id}
	if err == nil && thread.ID() == slot.id.Value && slot.id.Value != "" && peer.Err() == nil {
		slot.thread = thread
		slot.ready = true
		observation.Outcome, observation.Effective = "confirmed", call.Config
		return observation, nil
	}
	var rejection *appserver.RPCError
	if errors.As(err, &rejection) && slot.id == (runtime.NativeSessionID{}) {
		observation.Outcome = "rejected"
		return observation, errThreadRejected
	}
	return observation, runtime.ErrOutcomeUnknown
}

// Stop waits for bounded supervisor cleanup even if the request expires.
func (p *Port) Stop(_ context.Context, call runtime.NativeCreate, id runtime.NativeSessionID) (runtime.BindingStop, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	slot := p.slot
	if slot == nil {
		return runtime.BindingStop{}, runtime.ErrStopUnconfirmed
	}
	if call.CommandID == "" || id != slot.id || !slot.sameResource(call) ||
		!slot.ready && call.CommandID != slot.call.CommandID || slot.stopCommand != "" && call.CommandID != slot.stopCommand {
		return runtime.BindingStop{}, runtime.ErrConflict
	}
	slot.stopCommand = call.CommandID
	proof := runtime.BindingStop{BindingID: call.BindingID, OwnerID: call.OwnerID, NativeID: id}
	err := slot.stop()
	proof.TreeStopped = slot.stopped
	return proof, err
}

func (s *bindingSlot) sameResource(call runtime.NativeCreate) bool {
	return s.call.BindingID == call.BindingID && s.call.OwnerID == call.OwnerID && s.call.Generation == call.Generation &&
		s.call.TaskID == call.TaskID && s.call.RunID == call.RunID && s.call.RunGeneration == call.RunGeneration && s.call.Config == call.Config
}

// Close is the shutdown fallback. A normal release records the proof through
// the ledger before the invocation closes.
func (p *Port) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.slot == nil {
		return nil
	}
	return p.slot.stop()
}

func (s *bindingSlot) stop() error {
	s.stopping = true
	if !s.stopped && s.peer != nil {
		result, _ := s.peer.Close()
		<-s.drainDone
		s.stopped = result.TreeStopped
	}
	if !s.stopped {
		return runtime.ErrStopUnconfirmed
	}
	return nil
}
