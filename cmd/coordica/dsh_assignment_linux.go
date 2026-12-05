//go:build linux

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"coordica/internal/agent"
	"coordica/internal/agent/acpclient"
	"coordica/internal/apiclient"
	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/process"
	"coordica/internal/runner"
	"coordica/internal/runtime"
	"coordica/internal/runtimedsh"
	"coordica/internal/store"
	"golang.org/x/sys/unix"
)

func configureDSHAssignment(ctx context.Context, r *runner.Runner) error {
	cfg := r.Config()
	host, digest, err := readAssignedDSHHost(cfg.DataDir)
	if err != nil {
		return err
	}
	api, err := apiclient.New(cfg.CenterURL, cfg.Token, cfg.TLSCA)
	if err != nil {
		return err
	}
	pair := dshPair{node: cfg.NodeID, authority: api.TrustScope()}
	if err := pair.verify(ctx, api); err != nil {
		return err
	}
	r.DSHAssignment = func(ctx context.Context, assignment domain.Assignment, request agent.Request) (agent.Result, error) {
		return executeAssignedDSH(ctx, cfg.DataDir, host, digest, pair, api, assignment, request)
	}
	return nil
}

func readAssignedDSHHost(data string) (dshRuntimeHost, string, error) {
	host, digest, err := readDshRuntimeHost(data)
	if err != nil {
		return host, "", err
	}
	// In this mode the manifest is anchored to the whole private Runner
	// directory. The claimed Run selects a workspace inside it.
	if host.Workspace != data {
		return host, "", errors.New("assigned DSH manifest workspace must be the private Runner directory")
	}
	return host, digest, nil
}

func assignedDSHState(data, runID string) (string, error) {
	id, found := strings.CutPrefix(runID, "run_")
	if !found || len(id) != 32 || strings.ToLower(id) != id {
		return "", runtime.ErrInvalid
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", runtime.ErrInvalid
	}
	return filepath.Join(data, "dsh-assignments", runID), nil
}

func executeAssignedDSH(ctx context.Context, data string, host dshRuntimeHost, digest string, pair dshPair, api *apiclient.Client,
	assignment domain.Assignment, request agent.Request,
) (result agent.Result, err error) {
	run := assignment.Run
	if run.NodeID != pair.node || run.TaskID != assignment.Task.ID || run.Generation != assignment.Task.Generation ||
		run.AuthorizationVersion != assignment.Task.AuthorizationVersion || assignment.Task.ApprovedVersion == 0 ||
		assignment.Task.MaxRetries != 0 || assignment.Task.MaxRepairs != 0 ||
		run.ID != assignment.Task.CurrentRunID || run.State != "running" || run.Kind != "implement" ||
		run.Tool != "dsh" || request.Tool != "dsh" || !assignedDSHModel(run.Model, host.Model) || request.Model != run.Model ||
		request.ResumeSession != "" || request.ReasoningEffort != "" || request.Executable != host.Executable ||
		request.WorkDir != runner.AssignmentWorkspace(data, run.ID) || acpclient.PreflightTextPrompt(request.Prompt) != nil {
		return result, runtime.ErrConflict
	}
	state, err := assignedDSHState(data, run.ID)
	if err != nil {
		return result, err
	}
	if err := localfile.MkdirAllDurable(filepath.Dir(state), 0700); err != nil {
		return result, err
	}
	parent, err := openDshRuntimeDir(filepath.Dir(state))
	if err != nil {
		return result, err
	}
	_ = unix.Close(parent)
	// The assignment root is exclusive even when the initial claim reply is
	// replayed. Existing state is never used to issue a second prompt.
	access, err := prepareDshRuntimeState(dshRuntimeOptions{start: true}, state, digest)
	if err != nil {
		return result, errors.Join(process.ErrTreeNotStopped, err)
	}
	fd, err := openDshRuntimeDir(state)
	if err != nil {
		return result, err
	}
	_ = unix.Close(fd)
	db, err := store.Open(filepath.Join(state, "runtime.db"))
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	origin := runtime.DSHAssignmentOrigin{
		TaskID: run.TaskID, RunID: run.ID, NodeID: run.NodeID, TrustScope: pair.authority, Base: run.Base, Model: run.Model,
		RunGeneration: run.Generation, RunVersion: run.Version, AuthorizationVersion: run.AuthorizationVersion, PolicyVersion: run.PolicyVersion,
	}
	return runAssignedDSH(ctx, db, host, pair, state, access, api, origin, request)
}

func runAssignedDSH(ctx context.Context, db *store.Store, host dshRuntimeHost, pair dshPair, state string,
	access dshRuntimeAccess, api *apiclient.Client, origin runtime.DSHAssignmentOrigin, request agent.Request,
) (result agent.Result, err error) {
	lifetime, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	config := dshRuntimeBindingConfig(host, access.HostDigest, pair)
	config.ProfileRef = "assigned-dsh-loopback-v1:" + pair.authority
	port, err := runtimedsh.New(lifetime, config, assignedDSHNative(host, request.WorkDir, state))
	if err != nil {
		return result, err
	}
	defer func() {
		if closeErr := port.Close(); closeErr != nil {
			result.TreeStopped = false
			err = errors.Join(err, process.ErrTreeNotStopped, closeErr)
		}
	}()
	producer, err := runtime.NewBindingProducer(db, port.Config(), port)
	if err != nil {
		return result, err
	}
	ledger := runtime.New(db)
	credential := runtime.Credential{PrincipalID: dshPrincipal, Token: access.Token}
	if err := provisionDshRuntimeGrant(ctx, db, port.Config(), credential, true); err != nil {
		return result, err
	}
	pending, err := prepareRuntimeBinding(ctx, ledger, producer, credential, config.Target, "Assigned DSH implementation")
	if err != nil {
		return result, err
	}
	if err := ledger.RecordDSHAssignment(ctx, credential, origin, pending.ID); err != nil {
		return result, err
	}
	access.BindingID = pending.ID
	if err := writeDshRuntimeAccess(state, access); err != nil {
		return result, err
	}
	check, done := context.WithTimeout(ctx, 5*time.Second)
	current, err := readDSHCenterAssignment(check, api, origin.RunID)
	done()
	if err != nil {
		return result, err
	}
	if !matchesDSHCenterAssignment(current, origin) || current.Run.State != "running" || current.Task.CurrentRunID != origin.RunID ||
		current.Task.HoldReason != "" || current.Run.Quiescent {
		return result, runtime.ErrConflict
	}
	binding, err := producer.Produce(ctx, credential, pending.ID)
	if err != nil {
		return result, errors.Join(process.ErrTreeNotStopped, err)
	}
	turnCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	turn, turnErr := producer.RunTextTurn(turnCtx, credential, runtime.TurnRunRequest{
		BindingID: binding.ID, ExpectedVersion: binding.Version, Generation: binding.Generation, Ordinal: 1, Text: request.Prompt})
	cancel()
	release, stopErr := releaseDshRuntime(ctx, ledger, producer, credential, binding)
	if stopErr != nil {
		return result, errors.Join(process.ErrTreeNotStopped, turnErr, stopErr)
	}
	if turnErr == nil && turn.Status != "completed" {
		turnErr = runtime.ErrOutcomeUnknown
	}
	return agent.Result{TreeStopped: true, SessionID: release.NativeSessionID, OutputText: turn.Text}, turnErr
}

func assignedDSHModel(raw, model string) bool {
	var selected []string
	return json.Unmarshal([]byte(raw), &selected) == nil && len(selected) == 2 &&
		selected[0] == "deepseek-official" && selected[1] == model
}

func assignedDSHNative(host dshRuntimeHost, workspace, state string) runtimedsh.LocalConfig {
	return runtimedsh.LocalConfig{Executable: host.Executable, Workspace: workspace,
		StateRoot: filepath.Join(state, "native"), LoopbackURL: host.LoopbackURL}
}
