package appserver

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
)

const commandReviewMethod = "item/commandExecution/requestApproval"

// CommandReview is a live native callback; its display fields do not carry
// authority. Decide uses the adapter-owned snapshot, independent of edits to
// the exported values. The caller owns the explicit human decision.
type CommandReview struct {
	NativeRequestID json.RawMessage
	ItemID          string
	Command         string
	Directory       string
	ProcessID       int
	frame           Frame
}

func matchesCommandReviewConfiguration(raw json.RawMessage, config *Configuration, directory string) bool {
	fields := exactResultObject(raw, "approvalsReviewer")
	if config.Directory != directory || !visibleReviewLabel(directory) || fields["approvals_reviewer"] != nil ||
		json.Unmarshal(fields["approvalsReviewer"], &config.ApprovalsReviewer) != nil ||
		config.ApprovalsReviewer != "user" {
		return false
	}
	sandbox := exactResultObject(config.Sandbox, "type", "networkAccess")
	return len(sandbox) == 2 && string(sandbox["networkAccess"]) == "false"
}

func (t Turn) CommandReview(frame Frame) (CommandReview, error) {
	if !t.valid() || !t.thread.commandReview || !t.thread.peer.experimental {
		return CommandReview{}, ErrUnsupported
	}
	if frame.owner != t.thread.peer || frame.Method != commandReviewMethod {
		return CommandReview{}, ErrStaleRequest
	}
	peer := t.thread.peer
	copyFrame := Frame{Method: frame.Method, owner: peer, ID: bytes.Clone(frame.ID), Params: bytes.Clone(frame.Params)}
	review := CommandReview{frame: copyFrame}
	if !review.Active() || nativeScope(copyFrame.Params) != (requestScope{ThreadID: t.thread.id, TurnID: t.id}) {
		return CommandReview{}, ErrStaleRequest
	}
	item, command, err := commandReviewPrompt(copyFrame.Params, peer.directory)
	if err != nil {
		peer.closeCommandReview()
		return CommandReview{}, err
	}
	review.NativeRequestID = bytes.Clone(copyFrame.ID)
	review.ItemID, review.Command, review.Directory = item, command, peer.directory
	review.ProcessID = peer.process.PID()
	if !review.Active() {
		return CommandReview{}, ErrStaleRequest
	}
	return review, nil
}

// CommandReviewClosed identifies a valid callback fenced by its own native
// resolution or turn closure. It says nothing about command execution or
// whether any decision reached Codex.
func (t *Turn) CommandReviewClosed(frame Frame) bool {
	if t == nil || !t.valid() || !t.thread.commandReview || !t.thread.peer.experimental || frame.owner != t.thread.peer || frame.Method != commandReviewMethod {
		return false
	}
	key, err := idKey(frame.ID)
	if err != nil || nativeScope(frame.Params) != (requestScope{ThreadID: t.thread.id, TurnID: t.id}) {
		return false
	}
	p := t.thread.peer
	if _, _, err := commandReviewPrompt(frame.Params, p.directory); err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	stored, exists := p.native[key]
	w := p.commandReview
	return p.err == nil && exists && !stored.replied && stored.digest == fingerprint(frame) &&
		w != nil && w.nativeClosed && w.matchesRequest(key, stored)
}

// Active is a point-in-time observation; Decide repeats the check atomically
// with local queue acceptance.
func (c CommandReview) Active() bool {
	p := c.frame.owner
	key, err := idKey(c.frame.ID)
	if p == nil || err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	stored, ok := p.native[key]
	return ok && p.err == nil && !stored.replied && !stored.resolved && stored.digest == fingerprint(c.frame) &&
		p.commandReview != nil && p.commandReview.answerable(key, stored)
}

func (c CommandReview) Decide(decision string) (ResponseReceipt, error) {
	if decision != "accept" && decision != "decline" {
		return ResponseReceipt{}, ErrInvalidAnswer
	}
	if c.frame.owner == nil {
		return ResponseReceipt{}, ErrStaleRequest
	}
	return c.frame.owner.respond(c.frame, map[string]any{"id": c.frame.ID,
		"result": map[string]string{"decision": decision}}, true)
}

func commandReviewPrompt(raw json.RawMessage, directory string) (string, string, error) {
	fields := exactResultObject(raw, "threadId", "turnId", "itemId", "startedAtMs", "kind", "command", "cwd", "availableDecisions")
	if fields == nil || !commandReviewFields(fields) {
		return "", "", ErrProtocol
	}
	var wire struct {
		ItemID    string   `json:"itemId"`
		StartedAt int64    `json:"startedAtMs"`
		Kind      string   `json:"kind"`
		Command   string   `json:"command"`
		Directory string   `json:"cwd"`
		Decisions []string `json:"availableDecisions"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Kind != "command" || !validNativeID(wire.ItemID) || !visibleReviewLabel(wire.ItemID) ||
		wire.Directory != directory || !visibleReviewLabel(wire.Directory) ||
		!plainCommandReviewText(wire.Command) || !oneCommandAction(fields["commandActions"], wire.Command) {
		return "", "", ErrUnsupported
	}
	if !commandReviewDecisions(wire.Decisions) {
		return "", "", ErrUnsupported
	}
	return wire.ItemID, wire.Command, nil
}

func visibleReviewLabel(value string) bool {
	return value != "" && !strings.ContainsFunc(value, func(r rune) bool {
		return !unicode.IsPrint(r) || unicode.IsMark(r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
			r == unicode.ReplacementChar || r == '\u2800'
	})
}

func commandReviewFields(fields map[string]json.RawMessage) bool {
	for name, value := range fields {
		switch name {
		case "threadId", "turnId", "itemId", "startedAtMs", "kind", "command", "cwd", "availableDecisions", "commandActions":
		case "approvalId", "environmentId", "reason", "networkApprovalContext", "additionalPermissions",
			"proposedExecpolicyAmendment", "proposedNetworkPolicyAmendments":
			if string(value) != "null" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func plainCommandReviewText(command string) bool {
	// Restrict presentation to a single, untruncated printable line. No
	// command is inferred to be read-only, or approved from this syntax check.
	return command != "" && len(command) <= 1024 && strings.TrimSpace(command) == command &&
		!strings.ContainsAny(command, ";|&<>`") && !strings.Contains(command, "$(") && !strings.Contains(command, "...") &&
		!strings.ContainsFunc(command, func(r rune) bool { return r < ' ' || r > '~' })
}

func oneCommandAction(raw json.RawMessage, command string) bool {
	if raw == nil || string(raw) == "null" {
		return true
	}
	var actions []json.RawMessage
	if json.Unmarshal(raw, &actions) != nil || len(actions) != 1 {
		return false
	}
	fields := exactResultObject(actions[0], "type", "command")
	var action, kind string
	if json.Unmarshal(fields["command"], &action) != nil || action != command || json.Unmarshal(fields["type"], &kind) != nil {
		return false
	}
	switch kind {
	case "unknown":
		return len(fields) == 2
	case "read":
		return len(fields) == 4 && actionString(fields["name"], false) && actionString(fields["path"], false)
	case "listFiles", "search":
		for key, raw := range fields {
			switch {
			case key == "type" || key == "command":
			case key == "path" || kind == "search" && key == "query":
				if !actionString(raw, true) {
					return false
				}
			default:
				return false
			}
		}
		return true
	default:
		return false
	}
}

func actionString(raw json.RawMessage, optional bool) bool {
	if optional && (raw == nil || string(raw) == "null") {
		return true
	}
	var value string
	return json.Unmarshal(raw, &value) == nil && value != ""
}

func commandReviewDecisions(decisions []string) bool {
	seen := map[string]bool{}
	for _, decision := range decisions {
		switch decision {
		case "accept", "decline", "cancel":
		default:
			return false
		}
		if seen[decision] {
			return false
		}
		seen[decision] = true
	}
	return seen["accept"] && seen["decline"]
}
