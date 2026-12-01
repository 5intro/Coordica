package acpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"coordica/internal/jsoninput"
	"coordica/internal/process"
)

// Session pins a native ID to this Peer and its trusted canonical directory.
// Identity alone does not attest liveness, selected model, mode or authority.
type Session struct {
	peer          *Peer
	id, directory string
	epoch         string
}

func (s Session) ID() string        { return s.id }
func (s Session) Directory() string { return s.directory }

type sessionReply struct {
	session Session
	err     error
}

// NewSession shares one attempt per Peer with ResumeSession, including a known
// rejection. This is a conservative client policy, not an ACP protocol limit.
// It never authenticates, loads history, prompts, or selects model/permissions.
func (p *Peer) NewSession(ctx context.Context) (Session, error) {
	return p.openSession(ctx, "")
}

// ResumeSession requests the exact saved ID in the Peer's fixed host directory.
// It requires advertised resume support and never creates, loads or prompts.
// A correlated success binds the requested ID to this Peer. It need not echo
// the ID and cannot attest ownership, prior process stop or retained history.
func (p *Peer) ResumeSession(ctx context.Context, sessionID string) (Session, error) {
	if p == nil || !utf8.ValidString(p.directory) || !validSessionID(sessionID) {
		return Session{}, ErrProtocol
	}
	return p.openSession(ctx, sessionID)
}

func (p *Peer) openSession(ctx context.Context, resumeID string) (Session, error) {
	if p == nil || ctx == nil {
		return Session{}, ErrProtocol
	}
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	p.mu.Lock()
	if p.err != nil || p.info.ProtocolVersion != 1 {
		p.mu.Unlock()
		return Session{}, ErrDisconnected
	}
	if p.sessionClaimed {
		p.mu.Unlock()
		return Session{}, ErrSessionAllocated
	}
	if resumeID != "" && !p.info.AgentCapabilities.Session.Resume {
		p.mu.Unlock()
		return Session{}, fmt.Errorf("ACP peer did not advertise session/resume: %w", ErrUnsupported)
	}
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return Session{}, err
	}
	p.sessionClaimed, p.sessionPending = true, true
	p.sessionResumeID = resumeID
	p.sessionReply, p.sessionWriteDone = make(chan sessionReply, 1), make(chan struct{})
	resultChannel, writeDone := p.sessionReply, p.sessionWriteDone
	p.mu.Unlock()
	method := "session/new"
	params := map[string]any{"cwd": p.directory, "mcpServers": []any{}}
	if resumeID != "" {
		method = "session/resume"
		params["sessionId"] = resumeID
	}
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 2, "method": method, "params": params})
	go func() {
		defer close(writeDone)
		if err := p.process.Write(append(raw, '\n')); err != nil {
			p.fail(errors.Join(ErrOutcomeUnknown, err))
		}
	}()
	op, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result sessionReply
	select {
	case result = <-resultChannel:
	case <-p.failed:
		result = p.sessionFailure(resultChannel, p.Err())
	case <-op.Done():
		result = p.sessionFailure(resultChannel, op.Err())
	}
	if result.err != nil {
		var rejection *RPCError
		if errors.As(result.err, &rejection) {
			return Session{}, result.err
		}
	}
	if result.err == nil {
		result.err = p.Err()
	}
	if result.err != nil {
		status, stopErr := p.Close()
		cause := errors.Join(ErrOutcomeUnknown, result.err)
		if !status.TreeStopped {
			cause = errors.Join(cause, stopErr, process.ErrTreeNotStopped)
		}
		if resumeID != "" {
			return Session{}, &SessionResumeError{Cause: cause, RequestedSessionID: resumeID, Process: status}
		}
		p.mu.Lock()
		observed := p.sessionID
		p.mu.Unlock()
		return Session{}, &SessionCreationError{Cause: cause, NativeSessionID: observed, Process: status}
	}
	return result.session, nil
}

func (p *Peer) sessionFailure(replies <-chan sessionReply, cause error) sessionReply {
	select {
	case result := <-replies:
		if result.err != nil {
			return result
		}
	default:
	}
	return sessionReply{err: errors.Join(ErrOutcomeUnknown, cause)}
}

// Load replays history through session/update and is not implemented here,
// even when the agent advertises loadSession. No native request is sent.
func (p *Peer) LoadSession(context.Context, string) (Session, error) {
	return Session{}, ErrUnsupported
}

func (p *Peer) receiveSession(result, rpc []byte, hasError bool) error {
	p.mu.Lock()
	if !p.sessionPending {
		p.mu.Unlock()
		return ErrProtocol
	}
	p.sessionPending = false
	replies := p.sessionReply
	resumeID := p.sessionResumeID
	p.mu.Unlock()
	var reply sessionReply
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
		var err error
		reply.session, err = p.adoptSession(result, resumeID)
		if err != nil {
			return err
		}
	}
	replies <- reply
	return nil
}

func (p *Peer) adoptSession(result []byte, resumeID string) (Session, error) {
	values, err := object(result)
	if err != nil {
		return Session{}, err
	}
	var id string
	if decode(values, "sessionId", &id, resumeID == "") != nil {
		return Session{}, ErrProtocol
	}
	if resumeID == "" {
		if !validSessionID(id) {
			return Session{}, ErrProtocol
		}
		p.mu.Lock()
		p.sessionID = id // Keep the new allocation observation even if options are invalid.
		p.mu.Unlock()
	} else {
		if _, echoed := values["sessionId"]; echoed && id != resumeID {
			return Session{}, ErrProtocol
		}
		id = resumeID
	}
	if modes, exists := values["modes"]; exists && !bytes.Equal(bytes.TrimSpace(modes), []byte("null")) {
		if _, err := object(modes); err != nil {
			return Session{}, err
		}
	}
	options, provided, err := optionalConfigOptions(values)
	if err != nil {
		return Session{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return Session{}, p.err
	}
	p.sessionID = id
	p.updates.bind(id)
	p.replaceConfigLocked(options, provided)
	p.sessionReady = true
	return Session{peer: p, id: id, directory: p.directory, epoch: p.updates.epoch}, nil
}

const maxSessionIDBytes = 512

func validSessionID(id string) bool {
	return id != "" && len(id) <= maxSessionIDBytes && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}
