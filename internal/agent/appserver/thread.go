package appserver

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidTarget = errors.New("invalid native app-server target")
	ErrConfiguration = errors.New("native app-server configuration differs from the explicit selection")
)

// ThreadOptions selects native configuration, not authority to execute a Task.
// No model or permission fallback is supplied by this adapter. The trusted Peer
// workspace is used; arbitrary task-provided directories are not accepted here.
type ThreadOptions struct {
	Model             string
	ApprovalPolicy    string
	Sandbox           string
	ApprovalsReviewer string
}

// Configuration preserves what the native server reports. A configured mode is
// not an OS isolation attestation. Raw values require redaction before display.
type Configuration struct {
	NativeThreadID    string          `json:"-"`
	Model             string          `json:"model"`
	ModelProvider     string          `json:"modelProvider"`
	Directory         string          `json:"cwd"`
	ApprovalPolicy    json.RawMessage `json:"approvalPolicy"`
	ApprovalsReviewer string          `json:"-"`
	Sandbox           json.RawMessage `json:"sandbox"`
}

// Thread is an immutable native target owned by one live transport. It is not
// the durable Coordica Task, logical Thread, or a transferable session handle.
type Thread struct {
	peer          *Peer
	id            string
	commandReview bool
}

func (t Thread) ID() string { return t.id }

// StartThread creates only native context. It does not send work or start a Turn.
func StartThread(ctx context.Context, peer *Peer, options ThreadOptions) (Thread, Configuration, error) {
	return openThread(ctx, peer, "thread/start", "", options)
}

// ResumeThread binds a specific native ID without replaying its last input.
// The caller must first revalidate persisted instance/workspace/authority fences.
func ResumeThread(ctx context.Context, peer *Peer, id string, options ThreadOptions) (Thread, Configuration, error) {
	if !validNativeID(id) {
		return Thread{}, Configuration{}, ErrInvalidTarget
	}
	return openThread(ctx, peer, "thread/resume", id, options)
}

func openThread(ctx context.Context, peer *Peer, method, id string, options ThreadOptions) (Thread, Configuration, error) {
	if peer == nil || !options.valid() {
		return Thread{}, Configuration{}, ErrConfiguration
	}
	review := options.ApprovalsReviewer != ""
	if review && (method != "thread/start" || !peer.experimental) {
		return Thread{}, Configuration{}, ErrUnsupported
	}
	if err := peer.selectPeerMode(review); err != nil {
		return Thread{}, Configuration{}, err
	}
	params := map[string]any{"model": options.Model, "approvalPolicy": options.ApprovalPolicy,
		"sandbox": options.Sandbox, "cwd": peer.directory}
	if review {
		params["approvalsReviewer"] = options.ApprovalsReviewer
	}
	if id == "" {
		params["allowProviderModelFallback"] = false
	} else {
		params["threadId"] = id
	}
	var raw json.RawMessage
	if err := peer.call(ctx, method, params, &raw); err != nil {
		return Thread{}, Configuration{}, err
	}
	var result struct {
		Configuration
		Thread json.RawMessage `json:"thread"`
	}
	if exactResultObject(raw, "thread", "model", "modelProvider", "cwd", "approvalPolicy", "sandbox") == nil ||
		json.Unmarshal(raw, &result) != nil || exactResultObject(result.Sandbox, "type") == nil {
		return Thread{}, Configuration{}, peer.invalidResult()
	}
	got, err := threadID(result.Thread)
	if err != nil || id != "" && got != id || result.Model == "" || result.ModelProvider == "" || !filepath.IsAbs(result.Directory) {
		return Thread{}, result.Configuration, peer.invalidResult()
	}
	result.NativeThreadID = got
	if !options.matches(result.Configuration) || filepath.Clean(result.Directory) != peer.directory ||
		review && (!matchesCommandReviewConfiguration(raw, &result.Configuration, peer.directory) || !peer.bindCommandReviewThread(got)) {
		// No Turn has been started. Preserve the reported configuration for
		// reconciliation; do not retry, silently accept it, or start work.
		return Thread{}, result.Configuration, ErrConfiguration
	}
	return Thread{peer: peer, id: got, commandReview: review}, result.Configuration, nil
}

// Read retrieves native history, never starts work and never installs a binding.
// Its raw snapshot may include private messages and needs caller-owned redaction.
func (t Thread) Read(ctx context.Context, includeTurns bool) (json.RawMessage, error) {
	return ReadThread(ctx, t.peer, t.id, includeTurns)
}

// ReadThread reads a known native thread directly. It sends no resume, input,
// or work request. The caller owns the authority and privacy of the snapshot.
func ReadThread(ctx context.Context, peer *Peer, id string, includeTurns bool) (json.RawMessage, error) {
	if peer == nil || !validNativeID(id) {
		return nil, ErrInvalidTarget
	}
	var raw json.RawMessage
	if err := peer.Call(ctx, "thread/read", map[string]any{"threadId": id, "includeTurns": includeTurns}, &raw); err != nil {
		return nil, err
	}
	snapshot := exactResultObject(raw, "thread")["thread"]
	got, err := threadID(snapshot)
	if err != nil || got != id {
		return nil, peer.invalidResult()
	}
	return snapshot, nil
}

func (t Thread) valid() bool { return t.peer != nil && validNativeID(t.id) }

func threadID(raw json.RawMessage) (string, error) {
	var id string
	if json.Unmarshal(exactResultObject(raw, "id")["id"], &id) != nil || !validNativeID(id) {
		return "", ErrProtocol
	}
	return id, nil
}

func exactResultObject(raw json.RawMessage, required ...string) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	for _, name := range required {
		if fields[name] == nil || string(fields[name]) == "null" {
			return nil
		}
		for key := range fields {
			if key != name && strings.EqualFold(key, name) {
				return nil
			}
		}
	}
	return fields
}

const maxNativeIDBytes = 512

func validNativeID(id string) bool {
	return id != "" && len(id) <= maxNativeIDBytes && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func (o ThreadOptions) valid() bool {
	return validNativeID(o.Model) && (o.ApprovalPolicy == "untrusted" || o.ApprovalPolicy == "on-request" || o.ApprovalPolicy == "never") &&
		(o.Sandbox == "read-only" || o.Sandbox == "workspace-write" || o.Sandbox == "danger-full-access") &&
		(o.ApprovalsReviewer == "" || o.ApprovalsReviewer == "user" && o.ApprovalPolicy == "untrusted" && o.Sandbox == "read-only")
}

func (o ThreadOptions) matches(c Configuration) bool {
	var approval string
	var sandbox struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(c.ApprovalPolicy, &approval) != nil || json.Unmarshal(c.Sandbox, &sandbox) != nil {
		return false
	}
	types := map[string]string{"read-only": "readOnly", "workspace-write": "workspaceWrite", "danger-full-access": "dangerFullAccess"}
	return c.Model == o.Model && approval == o.ApprovalPolicy && sandbox.Type == types[o.Sandbox]
}

func (p *Peer) invalidResult() error {
	p.fail(ErrProtocol)
	return errors.Join(ErrOutcomeUnknown, ErrProtocol)
}
