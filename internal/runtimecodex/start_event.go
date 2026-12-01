package runtimecodex

import (
	"context"
	"encoding/json"
	"sync"

	"coordica/internal/agent/appserver"
	"coordica/internal/runtime"
)

const startupMethod = "thread/started"
const maxUnboundStartupIDs = 32

// StartEvent is local evidence of a matched native startup notification.
// It carries only identity fields and is never persisted or replayed here.
type StartEvent struct {
	Method            string                  `json:"method"`
	TaskID            string                  `json:"task_id"`
	RunID             string                  `json:"run_id"`
	RunGeneration     int64                   `json:"run_generation"`
	BindingID         string                  `json:"binding_id"`
	BindingGeneration int64                   `json:"binding_generation"`
	NativeID          runtime.NativeSessionID `json:"native_id"`
}

// AwaitStartup matches the one observed notification with an authorized ready
// snapshot from the binding producer. The caller owns ledger authorization.
func (p *Port) AwaitStartup(ctx context.Context, binding runtime.Binding) (StartEvent, error) {
	p.mu.Lock()
	if !p.readyBinding(binding) {
		p.mu.Unlock()
		return StartEvent{}, runtime.ErrConflict
	}
	capture := p.slot.startup
	p.mu.Unlock()
	select {
	case <-ctx.Done():
		return StartEvent{}, ctx.Err()
	case <-capture.settled:
		if !capture.matched {
			return StartEvent{}, runtime.ErrOutcomeUnknown
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.readyBinding(binding) {
		return StartEvent{}, runtime.ErrConflict
	}
	return StartEvent{Method: startupMethod, TaskID: binding.TaskID, RunID: binding.RunID,
		RunGeneration: binding.RunGeneration, BindingID: binding.ID, BindingGeneration: binding.Generation, NativeID: binding.NativeID}, nil
}

func (p *Port) readyBinding(binding runtime.Binding) bool {
	slot := p.slot
	return !p.closed && slot != nil && slot.ready && !slot.stopping && binding.State == "ready" && binding.Outcome == "confirmed" &&
		binding.CommandID == slot.call.CommandID && binding.NativeID == slot.id && slot.sameResource(runtime.NativeCreate{
		BindingID: binding.ID, OwnerID: binding.OwnerID, Generation: binding.Generation, TaskID: binding.TaskID,
		RunID: binding.RunID, RunGeneration: binding.RunGeneration, Config: binding.Config,
	})
}

type startupCapture struct {
	mu        sync.Mutex
	pending   map[string]struct{}
	expected  string
	ended     bool
	completed bool
	matched   bool

	settled chan struct{}
	done    chan struct{}
}

func newStartupCapture() *startupCapture {
	return &startupCapture{pending: make(map[string]struct{}), settled: make(chan struct{}), done: make(chan struct{})}
}

func (c *startupCapture) drain(events <-chan appserver.Frame) {
	defer close(c.done)
	for frame := range events {
		if id := startedThreadID(frame); id != "" {
			c.observe(id)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ended = true
	if c.expected != "" {
		c.complete(false)
	}
}

func startedThreadID(frame appserver.Frame) string {
	if frame.Method != startupMethod || len(frame.ID) != 0 {
		return ""
	}
	var params, thread map[string]json.RawMessage
	var id string
	if json.Unmarshal(frame.Params, &params) != nil || json.Unmarshal(params["thread"], &thread) != nil ||
		json.Unmarshal(thread["id"], &id) != nil || len(id) > 512 {
		return ""
	}
	return id
}

func (c *startupCapture) observe(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.completed {
		return
	}
	if c.expected != "" {
		if id == c.expected {
			c.complete(true)
		}
		return
	}
	if _, seen := c.pending[id]; seen {
		return
	}
	if len(c.pending) == maxUnboundStartupIDs {
		c.complete(false)
		return
	}
	c.pending[id] = struct{}{}
}

func (c *startupCapture) bind(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expected = id
	if _, seen := c.pending[id]; seen && id != "" {
		c.complete(true)
	} else if id == "" || c.ended {
		c.complete(false)
	}
	c.pending = nil
}

func (c *startupCapture) complete(matched bool) {
	if !c.completed {
		c.completed = true
		c.matched = matched
		c.pending = nil
		close(c.settled)
	}
}
