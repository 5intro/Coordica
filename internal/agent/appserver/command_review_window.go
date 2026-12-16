package appserver

import "encoding/json"

// A command-review peer has a single fresh Thread, Turn and native prompt.
// The read loop fences received frames before handing them to presentation.
// Every field is guarded by the owning Peer's mutex.
type commandReviewWindow struct {
	threadID       string
	turnID         string
	earlyClosureID string
	requestKey     string
	started        bool
	closed         bool
	nativeClosed   bool
}

func (p *Peer) selectPeerMode(review bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ready {
		return ErrDisconnected
	}
	if p.commandReview != nil || review && p.ordinaryPeer {
		return ErrUnsupported
	}
	if review {
		p.commandReview = &commandReviewWindow{}
	} else {
		p.ordinaryPeer = true
	}
	return nil
}

func (p *Peer) bindCommandReviewThread(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil || p.commandReview.closed {
		return false
	}
	p.commandReview.threadID = id
	return true
}

func (p *Peer) beginCommandReviewTurn(threadID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.commandReview
	if p.err != nil || w == nil || w.closed || w.started || w.threadID != threadID {
		return ErrStaleRequest
	}
	w.started = true
	return nil
}

func (p *Peer) bindCommandReviewTurn(id, status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.commandReview
	if w.turnID != "" && w.turnID != id {
		w.invalidate()
	} else if status != "inProgress" || w.earlyClosureID == id {
		w.closeFromNative()
	}
	w.turnID = id
}

func (p *Peer) closeCommandReview() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commandReview.invalidate()
}

func (w *commandReviewWindow) observeRequest(key string, scope requestScope, method string) {
	if w.requestKey != "" {
		w.invalidate()
		return
	}
	if w.closed {
		return
	}
	if !w.started || method != commandReviewMethod || scope.ThreadID != w.threadID ||
		!validNativeID(scope.TurnID) || w.turnID != "" && w.turnID != scope.TurnID {
		w.invalidate()
		return
	}
	w.turnID = scope.TurnID
	if w.earlyClosureID == scope.TurnID {
		w.closeFromNative()
		return
	}
	w.requestKey = key
}

func (w *commandReviewWindow) answerable(key string, request nativeRequest) bool {
	return !w.closed && w.matchesRequest(key, request)
}

func (w *commandReviewWindow) matchesRequest(key string, request nativeRequest) bool {
	return w.started && w.requestKey != "" && key == w.requestKey && request.threadID == w.threadID && request.turnID == w.turnID
}

func (w *commandReviewWindow) invalidate() {
	w.closed = true
	w.nativeClosed = false
}

func (w *commandReviewWindow) closeFromNative() {
	if !w.closed {
		w.closed = true
		w.nativeClosed = w.requestKey != ""
	}
}

func (p *Peer) expireCommandReviewTurn(frame Frame) {
	if frame.Method != "turn/completed" && frame.Method != "error" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	w := p.commandReview
	if w == nil || !w.started {
		return
	}
	scope, valid, terminal := commandReviewTurnClosure(frame)
	if scope.ThreadID != "" && scope.ThreadID != w.threadID || scope.TurnID != "" && w.turnID != "" && scope.TurnID != w.turnID {
		return
	}
	if !valid {
		w.invalidate()
	} else if terminal {
		switch {
		case w.turnID != "":
			w.closeFromNative()
		case w.earlyClosureID == "" || w.earlyClosureID == scope.TurnID:
			w.earlyClosureID = scope.TurnID
		default:
			w.invalidate()
		}
	}
}

func commandReviewTurnClosure(frame Frame) (scope requestScope, valid, terminal bool) {
	if frame.Method == "turn/completed" {
		params := exactResultObject(frame.Params, "threadId", "turn")
		turn := exactResultObject(params["turn"], "id", "status")
		scope = requestScope{ThreadID: notificationID(params["threadId"]), TurnID: notificationID(turn["id"])}
		var status string
		if len(params) != 2 || scope.ThreadID == "" || scope.TurnID == "" || json.Unmarshal(turn["status"], &status) != nil {
			return scope, false, false
		}
		terminal = status == "completed" || status == "failed" || status == "interrupted"
		return scope, terminal, terminal
	}
	params := exactResultObject(frame.Params, "threadId", "turnId", "error", "willRetry")
	scope = requestScope{ThreadID: notificationID(params["threadId"]), TurnID: notificationID(params["turnId"])}
	var retry bool
	var message string
	if len(params) != 4 || scope.ThreadID == "" || scope.TurnID == "" || json.Unmarshal(params["willRetry"], &retry) != nil ||
		json.Unmarshal(exactResultObject(params["error"], "message")["message"], &message) != nil {
		return scope, false, false
	}
	return scope, true, !retry
}

func notificationID(raw json.RawMessage) string {
	var id string
	if json.Unmarshal(raw, &id) == nil && validNativeID(id) {
		return id
	}
	return ""
}
