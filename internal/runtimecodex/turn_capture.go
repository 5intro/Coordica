package runtimecodex

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"unicode"

	"coordica/internal/agent/appserver"
	"coordica/internal/runtime"
)

const (
	maxUnboundTurnIDs = 32
	maxObservedTurns  = 64
)

type turnCapture struct {
	mu     sync.Mutex
	active *turnAttempt
	seen   map[string]struct{}
	ended  bool
	fenced bool
}

type turnAttempt struct {
	threadID      string
	nativeID      string
	initialStatus string
	command       chan appserver.Frame
	requested     bool
	early         map[string]turnEvidence
	evidence      turnEvidence
	overflow      bool
	settled       chan struct{}
	signaled      bool
}

type turnEvidence struct {
	finalID             string
	text                string
	invalidText         bool
	terminal            bool
	status              string
	failed              bool
	conflictingTerminal bool
}

func (c *turnCapture) begin(threadID string) (*turnAttempt, error) {
	return c.beginTurn(threadID, false)
}

func (c *turnCapture) beginTurn(threadID string, reviewed bool) (*turnAttempt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended || c.fenced {
		return nil, runtime.ErrOutcomeUnknown
	}
	if c.active != nil || len(c.seen) == maxObservedTurns {
		return nil, runtime.ErrConflict
	}
	a := &turnAttempt{threadID: threadID, early: make(map[string]turnEvidence), settled: make(chan struct{})}
	if reviewed {
		a.command = make(chan appserver.Frame, 1)
	}
	c.active = a
	return a, nil
}

func (c *turnCapture) retire(a *turnAttempt, uncertain bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == a {
		c.active = nil
		c.fenced = uncertain
	}
}

func (c *turnCapture) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ended = true
	if a := c.active; a != nil && a.nativeID != "" {
		a.signal()
	}
}

func (c *turnCapture) canReject(a *turnAttempt) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active == a && !a.overflow && !a.requested && len(a.early) == 0
}

func (c *turnCapture) bind(a *turnAttempt, nativeID, initialStatus string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, reused := c.seen[nativeID]
	if c.active != a || nativeID == "" || reused {
		return false
	}
	if c.seen == nil {
		c.seen = make(map[string]struct{})
	}
	c.seen[nativeID] = struct{}{}
	a.nativeID, a.initialStatus = nativeID, initialStatus
	a.evidence = a.early[nativeID]
	a.early = nil
	if c.ended || a.overflow || a.evidence.terminal {
		a.signal()
	}
	return true
}

func (c *turnCapture) observe(signal turnSignal) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.active
	if a == nil || a.threadID != signal.threadID || a.overflow {
		return
	}
	if a.nativeID != "" {
		if signal.turnID == a.nativeID {
			a.evidence.observe(signal)
			if a.evidence.terminal {
				a.signal()
			}
		}
		return
	}
	if _, old := c.seen[signal.turnID]; old {
		return
	}
	evidence, exists := a.early[signal.turnID]
	if !exists && len(a.early) == maxUnboundTurnIDs {
		a.overflow = true
		a.early = nil
		return
	}
	evidence.observe(signal)
	a.early[signal.turnID] = evidence
}

func (e *turnEvidence) observe(signal turnSignal) {
	switch signal.method {
	case "item/completed":
		if e.terminal && e.finalID == "" {
			return
		}
		if !wireID(signal.itemID) || !validTurnText(signal.text) || strings.TrimSpace(signal.text) == "" ||
			e.finalID != "" && (e.finalID != signal.itemID || e.text != signal.text) {
			e.invalidText = true
			return
		}
		e.finalID, e.text = signal.itemID, signal.text
	case "turn/completed":
		if e.terminal {
			e.conflictingTerminal = e.conflictingTerminal || e.status != signal.status
		} else {
			e.terminal, e.status = true, signal.status
		}
		e.failed = e.failed || signal.failed
	case "error":
		e.failed = true
	}
}

// result snapshots evidence after the reader has drained its queued frames.
// A terminal wakes the caller without freezing evidence on the reader thread.
func (c *turnCapture) result(a *turnAttempt) runtime.TerminalTurn {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := a.evidence
	result := unknownTurn(a.nativeID)
	matchingReply := a.initialStatus == "inProgress" || a.initialStatus == e.status
	if e.terminal && !a.overflow && !e.conflictingTerminal && matchingReply {
		switch e.status {
		case "failed", "interrupted":
			result.Status = e.status
		case "completed":
			if !e.failed && !e.invalidText && e.finalID != "" {
				result.Status, result.Text = e.status, e.text
			}
		}
	}
	return result
}

func (a *turnAttempt) signal() {
	if !a.signaled {
		a.signaled = true
		close(a.settled)
	}
}

type turnSignal struct {
	method   string
	threadID string
	turnID   string
	itemID   string
	text     string
	status   string
	failed   bool
}

func readTurnSignal(frame appserver.Frame) (turnSignal, bool) {
	if len(frame.ID) != 0 {
		return turnSignal{}, false
	}
	switch frame.Method {
	case "turn/started", "turn/completed", "item/started", "item/completed", "item/agentMessage/delta", "error":
	default:
		return turnSignal{}, false
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(frame.Params, &params) != nil {
		return turnSignal{}, false
	}
	signal := turnSignal{method: frame.Method, threadID: wireString(params["threadId"])}
	switch frame.Method {
	case "turn/started", "turn/completed":
		var turn map[string]json.RawMessage
		if json.Unmarshal(params["turn"], &turn) != nil {
			return turnSignal{}, false
		}
		signal.turnID = wireString(turn["id"])
		signal.status = wireString(turn["status"])
		errorValue := bytes.TrimSpace(turn["error"])
		signal.failed = len(errorValue) > 0 && !bytes.Equal(errorValue, []byte("null"))
	case "item/completed":
		signal.turnID = wireString(params["turnId"])
		var item map[string]json.RawMessage
		if json.Unmarshal(params["item"], &item) != nil || wireString(item["type"]) != "agentMessage" || wireString(item["phase"]) != "final_answer" {
			// This may disprove a no-side-effect rejection, but it cannot supply text.
			signal.method = ""
			break
		}
		signal.itemID = wireString(item["id"])
		signal.text = wireString(item["text"])
		if len(signal.text) > runtime.MaxTurnTextBytes {
			signal.text = ""
		}
	case "error":
		if !bytes.Equal(bytes.TrimSpace(params["willRetry"]), []byte("false")) {
			return turnSignal{}, false
		}
		signal.turnID = wireString(params["turnId"])
	default:
		signal.turnID = wireString(params["turnId"])
	}
	return signal, wireID(signal.threadID) && wireID(signal.turnID)
}

func wireString(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

func wireID(value string) bool {
	return value != "" && len(value) <= 512 && !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}
