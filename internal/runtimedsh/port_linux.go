// Package runtimedsh connects a local fixture binding to dsh's ACP profile.
// It requires host-provided network isolation and uses a synthetic account
// domain and a controlled loopback model endpoint. The scope attests local
// selection and storage identity, not production authentication or isolation.
package runtimedsh

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"coordica/internal/agent/acpclient"
	"coordica/internal/runtime"
)

// Port holds one owned ACP process. A different runtime owner constructs a new
// Port with the same host configuration to resume from durable storage.
type Port struct {
	lifetime context.Context
	config   runtime.BindingConfig
	native   launchConfig

	mu           sync.Mutex
	slot         *bindingSlot
	closed       bool
	beforeResume func(context.Context) error
	beforePrompt func(context.Context, runtime.Binding) error
}

type bindingSlot struct {
	call            runtime.NativeCreate
	requested       runtime.NativeSessionID
	observed        runtime.NativeSessionID
	launchDir       pathIdentity
	peer            *acpclient.Peer
	session         acpclient.Session
	ready           bool
	turnStarted     bool
	treeStopped     bool
	stopCommand     string
	stopProof       runtime.BindingStop
	stopUnconfirmed bool
}

var (
	_                  runtime.BindingPort       = (*Port)(nil)
	_                  runtime.BindingResumePort = (*Port)(nil)
	errInitialization                            = errors.New("controlled dsh ACP initialization failed")
	errSessionRejected                           = errors.New("controlled dsh ACP session request was rejected")
)

// New measures this host's controlled dsh scope without launching a process.
func New(lifetime context.Context, config runtime.BindingConfig, native LocalConfig) (*Port, error) {
	if lifetime == nil {
		return nil, runtime.ErrInvalid
	}
	if err := lifetime.Err(); err != nil {
		return nil, err
	}
	launch, config, err := prepareLaunch(config, native)
	if err != nil {
		return nil, err
	}
	return &Port{lifetime: lifetime, config: config, native: launch, beforeResume: native.BeforeResume, beforePrompt: native.BeforePrompt}, nil
}

// Config returns the measured configuration to bind in the durable ledger.
func (p *Port) Config() runtime.BindingConfig { return p.config }

func (p *Port) Create(ctx context.Context, call runtime.NativeCreate) (runtime.NativeCreation, error) {
	return p.open(ctx, call, runtime.NativeSessionID{})
}

func (p *Port) Resume(ctx context.Context, call runtime.NativeCreate, id runtime.NativeSessionID) (runtime.NativeCreation, error) {
	if id.Harness != harness || !validNativeID(id.Value) {
		return runtime.NativeCreation{Outcome: "not_sent"}, runtime.ErrInvalid
	}
	return p.open(ctx, call, id)
}

func (p *Port) open(ctx context.Context, call runtime.NativeCreate, id runtime.NativeSessionID) (runtime.NativeCreation, error) {
	notSent := runtime.NativeCreation{Outcome: "not_sent"}
	if p == nil || ctx == nil || call.Config != p.config || call.BindingID == "" || call.CommandID == "" ||
		call.OwnerID == "" || call.Generation <= 0 || call.TaskID == "" || call.RunID == "" || call.RunGeneration <= 0 {
		return notSent, runtime.ErrForbidden
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.slot != nil {
		return notSent, runtime.ErrConflict
	}
	slot := &bindingSlot{call: call, requested: id, treeStopped: true}
	p.slot = slot
	if err := ctx.Err(); err != nil {
		return notSent, err
	}
	config, err := p.native.preparePeer(slot)
	if err != nil {
		return notSent, errInitialization
	}
	if err := p.native.verify(); err != nil {
		return notSent, err
	}
	slot.treeStopped = false
	peer, err := acpclient.OpenWithLifetime(p.lifetime, ctx, config)
	if err != nil {
		var failed *acpclient.InitializationError
		if errors.As(err, &failed) {
			slot.treeStopped = failed.Process.TreeStopped
			return notSent, errInitialization
		}
		return runtime.NativeCreation{Outcome: "unknown"}, runtime.ErrOutcomeUnknown
	}
	slot.peer = peer
	info := peer.Info()
	if info.AgentInfo == nil || info.AgentInfo.Name != "deepseek-harness-acp" || info.AgentInfo.Version != "0.0.1" ||
		!info.AgentCapabilities.Session.Resume || !info.AgentCapabilities.Session.Close {
		return notSent, errInitialization
	}
	// Initialization is a separate exchange. Recheck identity before sending
	// the native session request as well as before starting the child.
	if err := p.native.verify(); err != nil {
		return notSent, err
	}
	if slot.requested != (runtime.NativeSessionID{}) && p.beforeResume != nil {
		if err := p.beforeResume(ctx); err != nil {
			return notSent, err
		}
		if err := p.native.verify(); err != nil {
			return notSent, err
		}
	}
	return p.openSession(ctx, slot)
}

func (p *Port) openSession(ctx context.Context, slot *bindingSlot) (runtime.NativeCreation, error) {
	var session acpclient.Session
	var err error
	if slot.requested == (runtime.NativeSessionID{}) {
		session, err = slot.peer.NewSession(ctx)
	} else {
		session, err = slot.peer.ResumeSession(ctx, slot.requested.Value)
	}
	if err != nil {
		var rejected *acpclient.RPCError
		if errors.As(err, &rejected) {
			return runtime.NativeCreation{Outcome: "rejected"}, errSessionRejected
		}
		var create *acpclient.SessionCreationError
		if errors.As(err, &create) && validNativeID(create.NativeSessionID) {
			slot.observed = runtime.NativeSessionID{Harness: harness, Value: create.NativeSessionID}
		}
		return runtime.NativeCreation{Outcome: "unknown", ID: slot.observed}, runtime.ErrOutcomeUnknown
	}
	if validNativeID(session.ID()) {
		slot.observed = runtime.NativeSessionID{Harness: harness, Value: session.ID()}
	}
	if slot.observed == (runtime.NativeSessionID{}) ||
		slot.requested != (runtime.NativeSessionID{}) && slot.observed != slot.requested ||
		session.Directory() != p.native.workspace.Path || !reportedModel(session, p.config.Target.Model) ||
		p.native.verify() != nil || slot.peer.Err() != nil || ctx.Err() != nil || p.lifetime.Err() != nil {
		return runtime.NativeCreation{Outcome: "unknown", ID: slot.observed}, runtime.ErrOutcomeUnknown
	}
	slot.session = session
	slot.ready = true
	return runtime.NativeCreation{Outcome: "confirmed", ID: slot.observed, Effective: p.config}, nil
}

func reportedModel(session acpclient.Session, model string) bool {
	options, err := session.ConfigOptions()
	if err != nil || !options.Available || options.SessionID != session.ID() {
		return false
	}
	for _, option := range options.Options {
		if option.ID == "model" {
			var selection []string
			return json.Unmarshal([]byte(option.CurrentValue), &selection) == nil &&
				len(selection) == 2 && selection[0] == provider && selection[1] == model
		}
	}
	return false
}

func validNativeID(id string) bool {
	return id != "" && len(id) <= 512 && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func (c launchConfig) preparePeer(slot *bindingSlot) (acpclient.Config, error) {
	if state, err := directoryIdentity(c.storage.Root.Path, true); err != nil || state != c.storage.Root {
		return acpclient.Config{}, runtime.ErrConflict
	}
	root, err := os.MkdirTemp(c.storage.Root.Path, "launch-")
	if err != nil {
		return acpclient.Config{}, err
	}
	slot.launchDir, err = directoryIdentity(root, true)
	if err != nil {
		return acpclient.Config{}, err
	}

	// These fresh directories prevent the dsh profile from loading a stored
	// account, credential, platform configuration, or bootstrap .env file.
	return acpclient.Config{
		Executable: c.executable.File.Path,
		Directory:  c.workspace.Path,
		Args:       []string{"--profile", "acp", "--patch", c.patchPath},
		Env: []string{
			"PATH=" + launchSearchPath, "LANG=C.UTF-8", "HOME=" + root,
			"TMPDIR=" + root, "XDG_CONFIG_HOME=" + filepath.Join(root, "config"),
			"XDG_CACHE_HOME=" + filepath.Join(root, "cache"), "XDG_DATA_HOME=" + filepath.Join(root, "data"),
			"XDG_STATE_HOME=" + filepath.Join(root, "state"),
			"DSH_HOME=" + filepath.Join(root, "dsh"), "DSH_AGENTS_HOME=" + filepath.Join(root, "agents"),
			"DSH_CONFORMANCE_PERSISTENCE_ROOT=" + c.storage.Sessions.Path, "DSH_TELEMETRY_DISABLED=1",
			"NARB_DISABLE_NATIVE_CACHE=1", "DEEPSEEK_BASE_URL=" + c.loopback, "DEEPSEEK_API_KEY=" + mockKey,
		},
	}, nil
}

// Stop addresses the owned process by binding, owner, generation and native
// ID. A ready binding's release command differs from its create/resume command.
func (p *Port) Stop(ctx context.Context, call runtime.NativeCreate, id runtime.NativeSessionID) (runtime.BindingStop, error) {
	if p == nil || ctx == nil {
		return runtime.BindingStop{}, runtime.ErrInvalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	slot := p.slot
	if slot == nil || !slot.matchesStop(call, id) {
		return runtime.BindingStop{}, runtime.ErrStopUnconfirmed
	}
	if slot.stopCommand != "" {
		return slot.stopProof, slot.stopError()
	}
	slot.stopCommand = call.CommandID
	proof := runtime.BindingStop{BindingID: call.BindingID, OwnerID: call.OwnerID, NativeID: id}
	if slot.ready && !slot.treeStopped {
		result, err := slot.session.CloseOrderly(ctx)
		slot.treeStopped = result.TreeStopped
		proof.SessionClosed = err == nil && result.TreeStopped && result.TreeExitedNaturally && !result.Canceled && result.ExitCode == 0 && p.native.verify() == nil
	}
	slot.forceStop()
	proof.TreeStopped = slot.treeStopped
	slot.stopProof = proof
	slot.stopUnconfirmed = !proof.TreeStopped || slot.ready && !proof.SessionClosed
	return proof, slot.stopError()
}

func (slot *bindingSlot) matchesStop(call runtime.NativeCreate, id runtime.NativeSessionID) bool {
	if call.CommandID == "" || slot.stopCommand != "" && call.CommandID != slot.stopCommand {
		return false
	}
	resource := slot.call
	resource.CommandID = call.CommandID
	if call != resource {
		return false
	}
	if slot.stopCommand != "" {
		return id == slot.stopProof.NativeID
	}
	if slot.ready {
		return id == slot.observed
	}
	return call.CommandID == slot.call.CommandID &&
		(id == slot.observed || id == slot.requested && slot.requested != (runtime.NativeSessionID{}))
}

func (slot *bindingSlot) stopError() error {
	if slot.stopUnconfirmed {
		return runtime.ErrStopUnconfirmed
	}
	return nil
}

// Close is a host-shutdown fallback. It does not certify a native release.
func (p *Port) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.slot != nil {
		p.slot.forceStop()
		if !p.slot.treeStopped {
			return runtime.ErrStopUnconfirmed
		}
	}
	return nil
}

func (slot *bindingSlot) forceStop() {
	if !slot.treeStopped && slot.peer != nil {
		result, _ := slot.peer.Close()
		slot.treeStopped = result.TreeStopped
	}
	if slot.treeStopped && slot.launchDir.Path != "" {
		if current, err := directoryIdentity(slot.launchDir.Path, true); err == nil && current == slot.launchDir {
			_ = os.RemoveAll(slot.launchDir.Path)
		}
	}
}
