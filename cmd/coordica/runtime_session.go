package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"coordica/internal/agent/appserver"
	"coordica/internal/localfile"
	"coordica/internal/runtime"
	"coordica/internal/runtimecodex"
	"coordica/internal/store"
)

type runtimeSessionOptions struct {
	data, workspace, executable, model, title string
	effort                                    string
	turns                                     []string
	resultToken                               string
}

type runtimeSessionReceipt struct {
	TaskID            string                   `json:"task_id"`
	RunID             string                   `json:"run_id"`
	RunGeneration     int64                    `json:"run_generation,omitempty"`
	BindingID         string                   `json:"binding_id"`
	BindingState      string                   `json:"binding_state"`
	NativeDisposition string                   `json:"native_disposition"`
	TreeStopped       bool                     `json:"tree_stopped"`
	Startup           *runtimecodex.StartEvent `json:"startup_event"`
	Turns             []runtime.TurnResult     `json:"turns,omitempty"`
}

// runtimeSession is an opt-in, local foreground entry point. It owns a fresh
// task ledger and one native session through startup and release.
func runtimeSession(ctx context.Context, args []string) (err error) {
	if len(args) > 0 && args[0] == "dsh" {
		return runtimeDshSession(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "results" {
		return runtimeSessionResults(ctx, args[1:])
	}
	f := flag.NewFlagSet("runtime-session", flag.ContinueOnError)
	var opts runtimeSessionOptions
	f.StringVar(&opts.data, "data", "", "New directory for the experimental task ledger and isolated Codex home")
	f.StringVar(&opts.workspace, "workspace", "", "Existing absolute native workspace")
	f.StringVar(&opts.executable, "codex", "", "Absolute trusted Codex executable")
	f.StringVar(&opts.model, "model", "", "Exact native model identifier")
	f.StringVar(&opts.title, "title", "", "Task title to record locally")
	turnsFile := f.String("turns-file", "", "Optional JSON array of exactly two text turns")
	f.StringVar(&opts.effort, "effort", "", "Exact native reasoning effort for the two text turns")
	resultReader := f.Bool("authorize-result-reader", false, "Add the local-results read grant using a token from stdin")
	if err = f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || !filepath.IsAbs(opts.data) || !filepath.IsAbs(opts.workspace) ||
		!filepath.IsAbs(opts.executable) || opts.model == "" || opts.title == "" {
		return errors.New("runtime-session requires absolute --data, --workspace and --codex, plus --model and --title")
	}
	if !runtime.ValidTargetModel(opts.model) {
		return errors.New("runtime-session --model must be a valid runtime model identifier")
	}
	if !runtime.ValidTaskTitle(opts.title) {
		return errors.New("runtime-session --title must be nonblank valid UTF-8 of at most 512 bytes")
	}
	opts.workspace, err = filepath.EvalSymlinks(opts.workspace)
	if err != nil {
		return err
	}
	if info, e := os.Stat(opts.workspace); e != nil || !info.IsDir() {
		return errors.New("runtime-session workspace must be an existing directory")
	}
	if info, e := os.Stat(opts.executable); e != nil || !info.Mode().IsRegular() {
		return errors.New("runtime-session Codex executable must be an existing file")
	}
	if found, e := exec.LookPath(opts.executable); e != nil || found != opts.executable {
		return errors.New("runtime-session Codex executable must be accessible at the exact --codex path")
	}
	if opts.turns, err = readRuntimeTurnInputs(*turnsFile, opts.effort); err != nil {
		return err
	}
	if *resultReader {
		if opts.resultToken, err = readRuntimeResultToken(os.Stdin); err != nil {
			return err
		}
	}
	if err = os.Mkdir(opts.data, 0700); err != nil {
		return fmt.Errorf("create new runtime-session data directory: %w", err)
	}
	if err = localfile.Protect(opts.data); err != nil {
		return err
	}
	path := filepath.Join(opts.data, "runtime.db")
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	credential, config, err := localRuntimeSessionTarget(ctx, db, opts)
	if err != nil {
		return errors.Join(err, db.Close())
	}
	receipt, runErr := executeRuntimeSession(ctx, db, opts, credential, config)
	if closeErr := db.Close(); closeErr != nil || receipt == nil {
		return errors.Join(runErr, closeErr)
	}
	if !*resultReader {
		receipt.RunGeneration = 0
	}
	if len(opts.turns) != 0 {
		read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		receipt.Turns, err = readReopenedTurnResults(read, path, credential, receipt.BindingID)
		if err != nil {
			return errors.Join(runErr, err)
		}
		if runErr == nil && !completedRuntimeTurns(receipt.Turns) {
			runErr = errors.New("runtime-session did not read two completed turns from the ledger")
		}
	}
	return errors.Join(runErr, json.NewEncoder(os.Stdout).Encode(receipt))
}

func localRuntimeSessionTarget(ctx context.Context, db *store.Store, opts runtimeSessionOptions) (runtime.Credential, runtime.BindingConfig, error) {
	const application, instance, node, principal = "local-experiment", "local-codex", "local", "local-session"
	const configRef = "local-read-only-v1"
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return runtime.Credential{}, runtime.BindingConfig{}, err
	}
	credential := runtime.Credential{PrincipalID: principal, Token: hex.EncodeToString(token[:])}
	manager := runtime.NewManager(db)
	target, err := manager.ConfigureInstance(ctx, runtime.Instance{ID: instance, ApplicationID: application, NodeID: node,
		Harness: "codex", ConfigRef: configRef, Enabled: true, Support: "unknown"}, 0)
	if err != nil {
		return runtime.Credential{}, runtime.BindingConfig{}, err
	}
	actions := []runtime.Action{runtime.Submit, runtime.Read, runtime.Register, runtime.SessionControl}
	if len(opts.turns) != 0 {
		actions = append(actions, runtime.StartTurn)
	}
	_, err = manager.ConfigureGrant(ctx, runtime.GrantConfig{
		Grant: runtime.Grant{ID: principal, ApplicationID: application, Enabled: true,
			Actions: actions,
			Targets: []runtime.TargetScope{{InstanceID: instance, NodeID: node}}},
		Token: credential.Token,
	}, 0)
	if err == nil && opts.resultToken != "" {
		_, err = manager.ConfigureGrant(ctx, runtime.GrantConfig{
			Grant: runtime.Grant{ID: localResultReader, ApplicationID: application, Enabled: true,
				Actions: []runtime.Action{runtime.Read},
				Targets: []runtime.TargetScope{{InstanceID: instance, NodeID: node}}},
			Token: opts.resultToken,
		}, 0)
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(opts.workspace)))
	config := runtime.BindingConfig{
		Target: runtime.Target{InstanceID: instance, InstanceVersion: target.Version, NodeID: node, Harness: "codex",
			Model: opts.model, Effort: opts.effort, WorkspaceRef: "local:" + fingerprint},
		InstanceConfigRef: configRef, ProfileRef: "isolated", WorkspaceFingerprint: fingerprint,
		ProtocolVersion: "codex-app-server-jsonrpc", ApprovalPolicy: "never", Sandbox: "read-only",
	}
	return credential, config, err
}

func isolatedCodexConfig(opts runtimeSessionOptions) (appserver.Config, error) {
	home, err := os.MkdirTemp(opts.data, "native-")
	if err != nil {
		return appserver.Config{}, err
	}
	if err = localfile.Protect(home); err != nil {
		return appserver.Config{}, err
	}
	env := []string{"CODEX_HOME=" + home, "HOME=" + home, "USERPROFILE=" + home,
		"XDG_CONFIG_HOME=" + home, "XDG_DATA_HOME=" + home, "XDG_CACHE_HOME=" + home,
		"XDG_STATE_HOME=" + home, "APPDATA=" + home, "LOCALAPPDATA=" + home,
		"TMPDIR=" + home, "TEMP=" + home, "TMP=" + home}
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "LANG", "LC_ALL"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return appserver.Config{Executable: opts.executable, Directory: opts.workspace, Env: env, Experimental: true}, nil
}

func prepareRuntimeSession(ctx context.Context, ledger *runtime.Ledger, producer *runtime.BindingProducer,
	credential runtime.Credential, target runtime.Target, title string,
) (runtime.Binding, error) {
	pending, err := prepareRuntimeBinding(ctx, ledger, producer, credential, target, title)
	if err != nil {
		return runtime.Binding{}, err
	}
	return producer.Produce(ctx, credential, pending.ID)
}

func prepareRuntimeBinding(ctx context.Context, ledger *runtime.Ledger, producer *runtime.BindingProducer,
	credential runtime.Credential, target runtime.Target, title string,
) (runtime.Binding, error) {
	task, err := ledger.SubmitTask(ctx, credential, runtime.SubmitTaskRequest{Key: "submit", Title: title})
	if err != nil {
		return runtime.Binding{}, err
	}
	run, err := ledger.RegisterRun(ctx, credential, runtime.RegisterRunRequest{Key: "register", TaskID: task.Task.ID,
		ExpectedVersion: task.Task.Version, ExpectedContextVersion: task.Context.Version, Target: target})
	if err != nil {
		return runtime.Binding{}, err
	}
	task, err = ledger.ReadTask(ctx, credential, task.Task.ID)
	if err != nil {
		return runtime.Binding{}, err
	}
	return producer.PrepareBinding(ctx, credential, runtime.PrepareBindingRequest{Key: "prepare", TaskID: task.Task.ID,
		RunID: run.Run.ID, RunGeneration: run.Run.Generation, ExpectedVersion: task.Task.Version})
}

func executeRuntimeSession(ctx context.Context, db *store.Store, opts runtimeSessionOptions,
	credential runtime.Credential, config runtime.BindingConfig,
) (receipt *runtimeSessionReceipt, err error) {
	native, err := isolatedCodexConfig(opts)
	if err != nil {
		return nil, err
	}
	lifetime, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	port, err := runtimecodex.New(lifetime, config, native)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, port.Close()) }()
	producer, err := runtime.NewBindingProducer(db, config, port)
	if err != nil {
		return nil, err
	}
	ledger := runtime.New(db)
	binding, err := prepareRuntimeSession(ctx, ledger, producer, credential, config.Target, opts.title)
	if err != nil {
		return nil, err
	}
	return observeAndReleaseRuntimeSession(ctx, ledger, producer, port, credential, binding, opts.turns)
}

func observeAndReleaseRuntimeSession(ctx context.Context, ledger *runtime.Ledger, producer *runtime.BindingProducer,
	port *runtimecodex.Port, credential runtime.Credential, binding runtime.Binding, turns []string,
) (*runtimeSessionReceipt, error) {
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	started, eventErr := port.AwaitStartup(wait, binding)
	cancel()
	var turnErr error
	if eventErr == nil {
		turnErr = runRuntimeSessionTurns(ctx, producer, credential, binding, turns)
	}
	cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	released, releaseErr := producer.Release(cleanup, credential, runtime.BindingRequest{Key: "release",
		BindingID: binding.ID, ExpectedVersion: binding.Version, Generation: binding.Generation})
	if releaseErr != nil {
		return nil, errors.Join(eventErr, turnErr, releaseErr)
	}
	read, cancelRead := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelRead()
	run, err := ledger.ReadRun(read, credential, binding.TaskID, binding.RunID)
	if err != nil {
		return nil, errors.Join(eventErr, turnErr, err)
	}
	result := runtimeSessionReceipt{TaskID: binding.TaskID, RunID: binding.RunID, RunGeneration: binding.RunGeneration, BindingID: binding.ID,
		BindingState: released.State, NativeDisposition: run.Run.NativeDisposition, TreeStopped: released.CleanupStopped}
	if eventErr == nil {
		result.Startup = &started
	}
	return &result, errors.Join(eventErr, turnErr)
}
