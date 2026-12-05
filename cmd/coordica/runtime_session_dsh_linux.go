package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"time"

	"coordica/internal/localfile"
	"coordica/internal/runtime"
	"coordica/internal/runtimedsh"
	"coordica/internal/store"
)

const (
	dshApplication = "local-dsh-experiment"
	dshInstance    = "local-dsh-loopback"
	dshNode        = "local"
	dshPrincipal   = "local-dsh-session"
)

type dshRuntimeOptions struct {
	start, results              bool
	root, title, release, input string
	runnerData                  string
	pair                        dshPair
}

type dshRuntimeReceipt struct {
	TaskID            string `json:"task_id"`
	RunID             string `json:"run_id"`
	BindingID         string `json:"binding_id"`
	NativeSessionID   string `json:"native_session_id"`
	BindingGeneration int64  `json:"binding_generation"`
	BindingState      string `json:"binding_state"`
	NativeDisposition string `json:"native_disposition"`
	TreeStopped       bool   `json:"tree_stopped"`
	ReleaseID         string `json:"release_id"`
}

func parseDshRuntimeOptions(args []string) (dshRuntimeOptions, error) {
	var opts dshRuntimeOptions
	if len(args) == 0 || (args[0] != "start" && args[0] != "resume" && args[0] != "results") {
		return opts, errors.New("usage: coordica runtime-session dsh start|resume|results --data <private host directory>")
	}
	opts.start, opts.results = args[0] == "start", args[0] == "results"
	f := flag.NewFlagSet("runtime-session dsh "+args[0], flag.ContinueOnError)
	var inputFile string
	f.StringVar(&opts.root, "data", "", "Absolute trusted local directory containing dsh-host.json")
	if !opts.results {
		f.StringVar(&opts.runnerData, "paired-runner-data", "", "Absolute data directory of the original paired Runner")
		f.StringVar(&inputFile, "input-file", "", "Absolute file containing one explicit UTF-8 turn")
		if opts.start {
			f.StringVar(&opts.title, "title", "", "Title for the new local Task")
		} else {
			f.StringVar(&opts.release, "release", "", "The current release ID printed by the preceding command")
		}
	}
	if err := f.Parse(args[1:]); err != nil {
		return opts, err
	}
	if f.NArg() != 0 || !filepath.IsAbs(opts.root) || opts.runnerData != "" && !filepath.IsAbs(opts.runnerData) || opts.start && strings.TrimSpace(opts.title) == "" ||
		!opts.start && !opts.results && (opts.release == "" || len(opts.release) > 128) {
		return opts, errors.New("dsh runtime-session requires absolute --data, with --title for start or --release for resume")
	}
	var inputErr error
	f.Visit(func(chosen *flag.Flag) {
		if chosen.Name == "input-file" {
			opts.input, inputErr = readDshRuntimeInput(inputFile)
		}
	})
	if inputErr != nil {
		return opts, inputErr
	}
	return opts, nil
}

func runtimeDshSession(ctx context.Context, args []string) error {
	if len(args) != 0 {
		switch args[0] {
		case "assignment-evidence":
			return dshAssignmentEvidenceCommand(ctx, args[1:])
		case "assignment-resume":
			return dshAssignedResumeCommand(ctx, args[1:])
		}
	}
	opts, err := parseDshRuntimeOptions(args)
	if err != nil {
		return err
	}
	if opts.results {
		return runtimeDshResults(ctx, opts.root)
	}
	if opts.runnerData != "" {
		opts.pair, err = readDshPair(ctx, opts.runnerData)
		if err != nil {
			return err
		}
	}
	unlock, err := lockDshRuntimeRoot(opts.root)
	if err != nil {
		return err
	}
	defer unlock()
	host, hostDigest, err := readDshRuntimeHost(opts.root)
	if err != nil {
		return err
	}
	state := filepath.Join(opts.root, "dsh-runtime")
	access, err := prepareDshRuntimeState(opts, state, hostDigest)
	if err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(state, "runtime.db"))
	if err != nil {
		return err
	}
	receipt, err := executeDshRuntime(ctx, db, opts, host, state, access)
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(receipt)
}

func prepareDshRuntimeState(opts dshRuntimeOptions, state, hostDigest string) (dshRuntimeAccess, error) {
	if !opts.start {
		if err := checkDshRuntimeDB(state); err != nil {
			return dshRuntimeAccess{}, err
		}
		return readDshRuntimeAccess(state, hostDigest)
	}
	// Reserve a fresh experiment before creating a grant. A partial start never
	// becomes a fresh experiment on retry and cannot overwrite an old ledger.
	if err := os.Mkdir(state, 0700); err != nil {
		return dshRuntimeAccess{}, errors.New("dsh start requires unused local state")
	}
	if err := localfile.MkdirAllDurable(filepath.Join(state, "native"), 0700); err != nil {
		return dshRuntimeAccess{}, err
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return dshRuntimeAccess{}, err
	}
	return dshRuntimeAccess{Token: hex.EncodeToString(secret[:]), HostDigest: hostDigest}, nil
}

func executeDshRuntime(ctx context.Context, db *store.Store, opts dshRuntimeOptions, host dshRuntimeHost,
	state string, access dshRuntimeAccess) (receipt dshRuntimeReceipt, err error) {
	ledger := runtime.New(db)
	credential := runtime.Credential{PrincipalID: dshPrincipal, Token: access.Token}
	var binding runtime.Binding
	ordinal := 1
	if !opts.start {
		binding, err = ledger.ReadBinding(ctx, credential, access.BindingID)
		if err != nil {
			return receipt, err
		}
		// A matching reference is only a selector. The ledger independently
		// authorizes the operation and verifies the original native stop receipt.
		if !opts.pair.matches(binding) {
			return receipt, errors.New("dsh continuation requires the original pairing")
		}
		if binding.State == "unknown" || binding.State == "resuming" {
			return receipt, runtime.ErrOutcomeUnknown
		}
		if binding.CommandID != opts.release || binding.State != "released" {
			return receipt, errors.New("dsh release receipt is stale or unavailable")
		}
		if opts.input != "" {
			ordinal, err = ledger.NextDshTurn(ctx, credential, binding.ID)
			if err != nil {
				return receipt, err
			}
		}
	}
	lifetime, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	config := dshRuntimeBindingConfig(host, access.HostDigest, opts.pair)
	if !opts.start {
		config = binding.Config
	}
	port, err := runtimedsh.New(lifetime, config, runtimedsh.LocalConfig{Executable: host.Executable, Workspace: host.Workspace,
		StateRoot: filepath.Join(state, "native"), LoopbackURL: host.LoopbackURL})
	if err != nil {
		return receipt, err
	}
	defer func() { err = errors.Join(err, port.Close()) }()
	producer, err := runtime.NewBindingProducer(db, port.Config(), port)
	if err != nil {
		return receipt, err
	}
	if opts.start {
		if err := provisionDshRuntimeGrant(ctx, db, port.Config(), credential, opts.input != ""); err != nil {
			return receipt, err
		}
		binding, err = prepareRuntimeSession(ctx, ledger, producer, credential, config.Target, opts.title)
	} else {
		binding, err = producer.Resume(ctx, credential, runtime.BindingRequest{Key: "dsh-resume-" + binding.CommandID,
			BindingID: binding.ID, ExpectedVersion: binding.Version, Generation: binding.Generation})
	}
	if err != nil {
		return receipt, err
	}
	var turnErr error
	if opts.start && opts.input != "" {
		access.BindingID = binding.ID
		turnErr = writeDshRuntimeAccess(state, access)
	}
	if turnErr == nil && opts.input != "" {
		turnErr = runDshRuntimeTurn(ctx, producer, credential, binding, ordinal, opts.input)
	}
	receipt, err = releaseDshRuntime(ctx, ledger, producer, credential, binding)
	if err == nil && opts.start && opts.input == "" {
		access.BindingID = binding.ID
		err = writeDshRuntimeAccess(state, access)
	}
	return receipt, errors.Join(turnErr, err)
}

func dshRuntimeBindingConfig(host dshRuntimeHost, digest string, pair dshPair) runtime.BindingConfig {
	return runtime.BindingConfig{Target: runtime.Target{InstanceID: dshInstance, InstanceVersion: 1, NodeID: pair.nodeID(),
		Harness: "dsh", Model: host.Model, WorkspaceRef: "dsh-host:" + digest}, InstanceConfigRef: "dsh-host:" + digest,
		ProfileRef: pair.profileRef(), ProtocolVersion: "acp-v1", ApprovalPolicy: "deny", Sandbox: "external"}
}

func provisionDshRuntimeGrant(ctx context.Context, db *store.Store, config runtime.BindingConfig, cred runtime.Credential, startTurn bool) error {
	manager := runtime.NewManager(db)
	if _, err := manager.ConfigureInstance(ctx, runtime.Instance{ID: dshInstance, ApplicationID: dshApplication,
		NodeID: config.Target.NodeID, Harness: "dsh", ConfigRef: config.InstanceConfigRef, Enabled: true, Support: "unknown"}, 0); err != nil {
		return err
	}
	actions := []runtime.Action{runtime.Submit, runtime.Read, runtime.Register, runtime.SessionControl}
	if startTurn {
		actions = append(actions, runtime.StartTurn)
	}
	_, err := manager.ConfigureGrant(ctx, runtime.GrantConfig{Grant: runtime.Grant{ID: cred.PrincipalID, ApplicationID: dshApplication,
		Enabled: true, Actions: actions,
		Targets: []runtime.TargetScope{{InstanceID: dshInstance, NodeID: config.Target.NodeID}}}, Token: cred.Token}, 0)
	return err
}

func releaseDshRuntime(ctx context.Context, ledger *runtime.Ledger, producer *runtime.BindingProducer,
	credential runtime.Credential, binding runtime.Binding) (dshRuntimeReceipt, error) {
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	released, err := producer.Release(closeCtx, credential, runtime.BindingRequest{Key: "dsh-release-" + binding.CommandID,
		BindingID: binding.ID, ExpectedVersion: binding.Version, Generation: binding.Generation})
	if err != nil || released.State != "released" || !released.CleanupStopped {
		return dshRuntimeReceipt{}, errors.Join(runtime.ErrStopUnconfirmed, err)
	}
	run, err := ledger.ReadRun(closeCtx, credential, released.TaskID, released.RunID)
	if err != nil || run.Run.NativeDisposition != "session_stopped" {
		return dshRuntimeReceipt{}, errors.Join(runtime.ErrStopUnconfirmed, err)
	}
	return dshRuntimeReceipt{TaskID: released.TaskID, RunID: released.RunID, BindingID: released.ID,
		NativeSessionID: released.NativeID.Value, BindingGeneration: released.Generation, BindingState: released.State,
		NativeDisposition: run.Run.NativeDisposition, TreeStopped: released.CleanupStopped, ReleaseID: released.CommandID}, nil
}
