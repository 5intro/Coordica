package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"coordica/internal/agent"
	"coordica/internal/apiclient"
	"coordica/internal/app"
	"coordica/internal/centerhost"
	"coordica/internal/chatprofile"
	"coordica/internal/domain"
	"coordica/internal/filelock"
	githubhost "coordica/internal/github"
	"coordica/internal/gitops"
	"coordica/internal/httpapi"
	"coordica/internal/mcp"
	"coordica/internal/networkconfig"
	"coordica/internal/relay"
	"coordica/internal/runner"
	"coordica/internal/selfupdate"
	"coordica/internal/store"
	"coordica/web"
)

const version = domain.SourceVersion

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e := run(ctx, os.Args[1:]); e != nil {
		slog.Error("coordica", "error", e)
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: coordica serve|pair|runner|ctl|runtime-session|mcp|chat-init|setup|doctor|tls|restore|version|supervise")
	}
	if args[0] == "update-compatibility" {
		if len(args) != 1 {
			return errors.New("static update compatibility takes no arguments")
		}
		return json.NewEncoder(os.Stdout).Encode(selfupdate.Compatibility(domain.APIVersion, store.DataSchemaVersion))
	}

	child, err := selfupdate.ChildFromEnvironment()
	if err != nil {
		return err
	}
	if child != nil && args[0] != "serve" && args[0] != "runner" {
		return errors.New("supervised child supports only foreground Center or Runner")
	}
	if child == nil {
		unlock, err := selfupdate.GuardDedicatedInstallation()
		if err != nil {
			return err
		}
		defer unlock()
	}
	switch args[0] {
	case "supervise":
		return selfupdate.SupervisorCLI(ctx, args[1:], domain.APIVersion, os.Stdout, os.Stderr)
	case "version":
		build := selfupdate.CurrentBuild()
		if build.Clean && build.Tag != "" {
			fmt.Println(build.Tag)
		} else {
			fmt.Println(version)
		}
		return nil
	case "host-config":
		return hostConfig(args[1:])
	case "host":
		return host(ctx, args[1:])
	case "center-serve":
		return centerServe(ctx, args[1:])
	case "serve":
		return serve(ctx, args[1:])
	case "pair":
		return pair(ctx, args[1:])
	case "runner":
		return runRunner(ctx, args[1:])
	case "ctl":
		return ctl(ctx, args[1:])
	case "runtime-session":
		return runtimeSession(ctx, args[1:])
	case "mcp":
		return serveMCP(ctx, args[1:])
	case "chat-init":
		return chatInit(ctx, args[1:])
	case "setup":
		return setup(ctx, args[1:])
	case "doctor":
		return doctor(ctx, args[1:])
	case "tls":
		return certificate(args[1:])
	case "restore":
		return restore(ctx, args[1:])
	case "maintenance":
		return maintenance(ctx, args[1:])

	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
func serve(ctx context.Context, args []string) error { return serveFixed(ctx, args, nil, "") }
func serveFixed(ctx context.Context, args []string, host *centerhost.Config, hostPath string) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	dir := f.String("data", ".coordica-center", "Center directory")
	pilotRouting := f.Bool("codex-pilot-routing", false, "Allow Owner-selected Codex Runner routing in an isolated project")
	leaderExecutable := f.String("leader-executable", "", "Optional trusted native Codex executable override")
	leaderTools := f.String("leader-tools-file", "", "Optional trusted local Leader tool registrations")
	leaderExecutables := executableFlags{}
	f.Var(&leaderExecutables, "leader-tool-executable", "Trusted Leader tool=executable override (repeatable)")
	addr := f.String("listen", "127.0.0.1:8080", "HTTP(S) listen address")
	relayFile := relayConfigFlag(f)
	console := f.String("console-listen", "127.0.0.1:8080", "Machine-local HTTP console address")
	runnerURL := f.String("runner-url", "", "Advertised HTTPS Runner URL (required for wildcard listeners to produce remote setup instructions)")
	runnerConsole := f.String("local-runner-console", "http://127.0.0.1:8081", "Local Runner viewer link (off hides it; does not start a Runner)")
	localDevelopment := f.Bool("local-development", true, "Register an embedded Center execution host without manual pairing (starts with new work disabled)")
	cert := f.String("tls-cert", "", "PEM certificate")
	key := f.String("tls-key", "", "PEM private key")
	authFile := f.String("git-auth-file", "", "Center-only file containing HTTPS Authorization header value")
	authRemote := f.String("git-auth-remote", "", "Exact HTTPS repository URL authorized by git-auth-file")
	githubRepository := f.String("github-repository", "", "Fixed owner/repository allowed for GitHub PR operations")
	githubTokenFile := f.String("github-token-file", "", "Center-only absolute file containing a GitHub API token")
	if e := f.Parse(args); e != nil {
		return e
	}
	if f.NArg() != 0 {
		return errors.New("serve takes flags only")
	}
	child, e := selfupdate.ChildFromEnvironment()
	if e != nil {
		return e
	}
	if child != nil && host != nil {
		return errors.New("supervisor cannot manage an existing host service")
	}
	ctx, stopForUpdate := context.WithCancel(ctx)
	defer stopForUpdate()
	var gate *selfupdate.AdmissionGate
	if child != nil {
		gate = selfupdate.NewAdmissionGate()
		selfupdate.ClearChildEnvironment()
	}
	wrap := func(h http.Handler) http.Handler {
		if gate != nil {
			return gate.Wrap(h)
		}
		return h
	}

	leader, e := newLeaderExecutor(*leaderExecutable, *leaderTools, leaderExecutables)
	if e != nil {
		return e
	}
	viewerURL, e := localRunnerConsoleURL(*runnerConsole)
	if e != nil {
		return e
	}
	absolute, e := filepath.Abs(*dir)
	if e != nil {
		return e
	}
	route := centerRoute{runner: *addr, console: *console, advertised: *runnerURL, cert: *cert, key: *key}
	if e = route.configure(f, *relayFile, absolute, []string{*authFile, *githubTokenFile}); e != nil {
		return e
	}
	identityPaths := []string{route.cert, route.key, *relayFile, *authFile, *githubTokenFile, *leaderTools}
	if route.via != nil {
		identityPaths = append(identityPaths, route.via.PrivatePaths()...)
	}
	if e = os.MkdirAll(absolute, 0700); e != nil {
		return e
	}
	release, e := filelock.Acquire(filepath.Join(absolute, "center.lock"))
	if e != nil {
		return fmt.Errorf("center directory already in use: %w", e)
	}
	defer release()
	network, e := networkconfig.LoadSettings(absolute)
	if e != nil {
		return e
	}
	if e = route.loadTLS(absolute); e != nil {
		return e
	}
	db, e := store.Open(filepath.Join(absolute, "coordica.db"))
	if e != nil {
		return e
	}
	defer db.Close()
	s := app.New(db, absolute)
	if e = s.VerifyUpdateWitness(ctx, selfupdate.CurrentBuild().Commit, false, identityPaths...); e != nil {
		return e
	}
	s.CodexPilotRouting = *pilotRouting
	s.LeaderCatalog = leader
	tokenPath, e := s.Bootstrap(ctx)
	if e != nil {
		return e
	}
	g := gitops.New("git")
	if *authFile != "" {
		raw, e := os.ReadFile(*authFile)
		if e != nil {
			return e
		}
		g, e = g.WithHTTPSAuthorization(*authRemote, strings.TrimSpace(string(raw)))
		if e != nil {
			return e
		}
	}
	var githubAdapter *githubhost.Client
	if *githubRepository != "" || *githubTokenFile != "" {
		githubAdapter, e = githubhost.New(*githubRepository, *githubTokenFile)
		if e != nil {
			return e
		}
		if *authFile == "" {
			remote := "https://github.com/" + *githubRepository + ".git"
			authorization, err := githubAdapter.HTTPSAuthorization(remote)
			if err != nil {
				return err
			}
			// Let the adapter recognize case-equivalent forms of its fixed
			// repository, including before the project has been created.
			g, err = g.WithHTTPSAuthorizationMatching(remote, authorization, githubAdapter.MatchesRepositoryURL)
			if err != nil {
				return err
			}
		}
	}
	if e = s.RecoverCenter(ctx); e != nil {
		return e
	}
	planning := &app.PlanningWorker{Service: s, Executor: leader, ExecutionAdapter: "codex"}
	if e = planning.Recover(ctx); e != nil {
		return e
	}
	privatePaths := []string{absolute}
	if route.via != nil {
		privatePaths = append(privatePaths, route.via.PrivatePaths()...)
		privatePaths = append(privatePaths, route.key)
	}
	if *leaderTools != "" {
		privatePaths = append(privatePaths, *leaderTools)
	}
	for _, secret := range []string{*authFile, *githubTokenFile} {
		if secret != "" {
			privatePaths = append(privatePaths, secret)
		}
	}
	if host != nil {
		privatePaths = append(privatePaths, host.ChatProfile, hostPath)
	}
	s.Source = g.WithAnalysisPrivatePaths(privatePaths)
	initialization := &app.InitializationWorker{Service: s, Executor: leader}
	if e = initialization.Recover(ctx); e != nil {
		return e
	}
	integration := &app.Integrator{Service: s, Git: g}
	prInspection := &app.PRInspection{Service: s}
	if githubAdapter != nil {
		integration.PullRequests = githubAdapter
		prInspection.Host = githubAdapter
	}
	network.SandboxProbe = func(ctx context.Context) networkconfig.ProbeResult {
		return agent.ProbeNativeSandboxTransport(ctx, strings.TrimSpace(*leaderExecutable), absolute)
	}
	api := &httpapi.Server{PRInspection: prInspection, Network: network, Service: s, Integration: integration, UI: web.FS(), Updates: selfupdate.NewManager(ctx, domain.APIVersion, filepath.Join(absolute, "updates"))}
	var embedded *embeddedCenterRunner
	var embeddedInitUncertain bool
	if child != nil {
		api.Updates.SetSupervisedChild(child)
		api.Updates.SetReadiness(func(checkCtx context.Context, phase string, verify bool) domain.UpdateReadiness {
			r := s.UpdateReadiness(checkCtx, phase, child.SupportsStationaryPreservation(), verify)
			if embedded != nil {
				local := embedded.r.UpdateReadiness(phase)
				r.Ready = r.Ready && local.Ready
				r.Blockers = append(r.Blockers, local.Blockers...)
				r.Notices = append(r.Notices, local.Notices...)
			}

			if _, err := os.Lstat(filepath.Join(absolute, "updates", selfupdate.PreservationProbeMarker)); !errors.Is(err, os.ErrNotExist) {
				r.Ready = false
				r.Blockers = append(r.Blockers, domain.UpdateIssue{Code: "compatibility_probe_unsettled", Kind: "compatibility", Message: "原兼容性检查停止回执尚未确认。", Impact: "尚不能安全替换程序。", Action: "核对原检查进程树与维护回执，不要强制升级。"})
			}
			if embeddedInitUncertain {
				r.Ready = false
				r.Blockers = append(r.Blockers, domain.UpdateIssue{Code: "local_executor_unavailable", Kind: "runner", Message: "Center 本机执行器状态未能核实。", Impact: "可能仍有待交接执行或回执。", Action: "在 Agent 管理核对本机节点和原执行记录。"})
			}
			return r
		})
		api.Updates.EnableActivation(func(id string, signed []byte, stagedPath string) error {
			if *relayFile != "" {
				if err := updateRelayPreflight(*relayFile, true); err != nil {
					return err
				}
			}
			if err := child.ValidateInstall(domain.APIVersion, id, signed, stagedPath); err != nil {
				return err
			}
			preserve := child.SupportsStationaryPreservation()
			preliminary := s.UpdateReadiness(ctx, "activation", preserve, true)
			if !preliminary.Ready {
				return &domain.UpdateBlocked{Readiness: preliminary}
			}
			targetCommit := ""
			needsPreservation := false
			requiredDelivery := 0
			for _, n := range preliminary.Notices {
				if n.Code == "candidate_preserved" || n.Code == "delivery_outcome_preserved" {
					needsPreservation = true
				}
				if n.Code == "delivery_outcome_preserved" {
					requiredDelivery = domain.DeliveryOutcomeContractVersion
				}
			}
			if needsPreservation {
				var err error
				targetCommit, err = child.ValidatePreservationTarget(ctx, domain.APIVersion, store.DataSchemaVersion, id, signed, stagedPath, requiredDelivery)
				if err != nil {
					return err
				}
			}
			commit := func() error {
				return gate.Freeze(ctx, func() error {
					final := s.UpdateReadiness(ctx, "activation", preserve, true)
					if !final.Ready {
						return &domain.UpdateBlocked{Readiness: final}
					}
					needsWitness := false
					for _, n := range final.Notices {
						if n.Code == "candidate_preserved" || n.Code == "delivery_outcome_preserved" {
							needsWitness = true
							if targetCommit == "" || (n.Code == "delivery_outcome_preserved" && requiredDelivery != domain.DeliveryOutcomeContractVersion) {
								final.Ready = false
								final.Blockers = append(final.Blockers, domain.UpdateIssue{Code: "target_compatibility_unverified", Kind: "compatibility", Message: "候选状态已变化；目标构建的保全兼容性尚未核实。", Impact: "未更换程序，完整保留成果。", Action: "重新预检并明确重试激活。"})
								return &domain.UpdateBlocked{Readiness: final}
							}
						}
					}
					var prepare func() (func() error, error)
					if needsWitness {
						prepare = func() (func() error, error) {
							return s.PrepareUpdateWitnessForHandoff(ctx, selfupdate.CurrentBuild().Commit, targetCommit, identityPaths...)
						}
					}
					return commitCenterUpdateHandoff(child.EnsureInstallAbsent, prepare, func() error { return child.RequestInstall(id, signed, stagedPath) })
				})
			}
			if embeddedInitUncertain {
				return errors.New("Center local executor state unavailable; reconcile prior records before update")
			}
			if err := embedded.maintenance(ctx, commit); err != nil {
				return err
			}
			api.Updates.MarkRestarting(id)
			stopForUpdate()
			return nil
		})
	}
	if host != nil {
		manager := centerManager(hostPath)
		api.Host = manager
	}
	var endpoints []centerEndpoint
	if route.via == nil {
		handler := api.RunnerHandler()
		if route.shared {
			handler = api.Handler()
		}
		listen, err := net.Listen("tcp", route.runner)
		if err != nil {
			return err
		}
		defer listen.Close()
		route.runner = listen.Addr().String()
		endpoints = append(endpoints, centerEndpoint{server: consoleHTTPServer(wrap(handler)), listener: listen, cert: *cert, key: *key})
	}
	if !route.shared {
		local, err := net.Listen("tcp", route.console)
		if err != nil {
			return fmt.Errorf("console listen: %w", err)
		}
		defer local.Close()
		endpoints = append(endpoints, centerEndpoint{server: consoleHTTPServer(wrap(api.AdminHandler())), listener: local})
		route.console = local.Addr().String()
	} else {
		route.console = route.runner
	}
	api.ConnectionInfo, e = centerConnectionInfo(route.runner, route.console, route.advertised, absolute, route.pair)
	if e != nil {
		return e
	}
	api.ConnectionInfo.RunnerConsoleURL = viewerURL
	if *localDevelopment {
		tools, toolErr := loadToolDefinitions(*leaderTools)
		executables := map[string]string{}
		for id, path := range leaderExecutables {
			executables[id] = path
		}
		if *leaderExecutable != "" && executables["codex"] == "" {
			executables["codex"] = *leaderExecutable
		}
		if toolErr == nil {
			embedded, toolErr = newEmbeddedCenterRunner(ctx, s, api, absolute, tools, executables, wrap)
		}
		if toolErr != nil {
			_, priorErr := os.Lstat(filepath.Join(absolute, "local-agent"))
			embeddedInitUncertain = !errors.Is(priorErr, os.ErrNotExist)
			// Keep the existing Center and remote Runner workflow available.
			// No credentials/path are emitted and no replacement identity generated.
			slog.Warn("Center local executor unavailable", "status", "check local identity and tool configuration")
		} else {
			api.FormalExecution = embedded.r
			defer embedded.endpoint.listener.Close()
			endpoints = append(endpoints, embedded.endpoint)
			// The embedded host is controlled in Agent Management, not a second viewer.
			api.ConnectionInfo.RunnerConsoleURL = ""
		}
	} else {
		_, priorErr := os.Lstat(filepath.Join(absolute, "local-agent"))
		embeddedInitUncertain = !errors.Is(priorErr, os.ErrNotExist)
	}
	if e = s.VerifyUpdateWitness(ctx, selfupdate.CurrentBuild().Commit, true, identityPaths...); e != nil {
		return e
	}
	if e = child.Ready(ctx); e != nil {
		return e
	}
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var workers sync.WaitGroup
	start := func(interval time.Duration, fn func(context.Context) error) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			tick := time.NewTicker(interval)
			defer tick.Stop()
			for {
				select {
				case <-workerCtx.Done():
					return
				case <-tick.C:
					var leave func()
					if gate != nil {
						var ok bool
						leave, ok = gate.Enter()
						if !ok {
							continue
						}
					}
					e := fn(workerCtx)
					if leave != nil {
						leave()
					}
					if e != nil && !errors.Is(e, domain.ErrNotFound) && !errors.Is(e, context.Canceled) {
						slog.Warn("background work", "error", e)
					}
				}
			}
		}()
	}
	result := make(chan error, len(endpoints)+1)
	for _, endpoint := range endpoints {
		go func() {
			if endpoint.cert != "" {
				result <- endpoint.server.ServeTLS(endpoint.listener, endpoint.cert, endpoint.key)
			} else {
				result <- endpoint.server.Serve(endpoint.listener)
			}
		}()
	}
	if child != nil {
		if e = supervisedCenterHealth(ctx, route.console); e != nil {
			return e
		}
		if e = child.Started(ctx); e != nil {
			return e
		}
		gate.Open()
	}
	if embedded != nil {
		embedded.active.Store(true)
		workers.Add(1)
		go func() { defer workers.Done(); embedded.run(workerCtx) }()
	}
	// Lease expiry must remain responsive while a long validation command runs.
	start(time.Second, s.Expire)
	start(time.Second, s.ExpireDSHResourceHolds)
	start(time.Second, integration.Tick)
	start(time.Second, prInspection.Tick)
	verification := &app.VerificationWorker{Integration: integration}
	start(time.Second, verification.Tick)
	start(time.Second, func(ctx context.Context) error {
		if e := initialization.Tick(ctx); e != nil {
			return e
		}
		return planning.Tick(ctx)
	})
	if route.via != nil {
		workers.Add(1)
		go func() {
			defer workers.Done()
			result <- relay.ServeCenter(workerCtx, *route.via, route.serverTLS, wrap(api.RunnerHandler()))
		}()
	}
	slog.Info("center ready", "listen", route.runner, "relay_configured", route.via != nil,
		"console", "http://"+route.console, "owner_token_file", tokenPath, "version", version)
	select {
	case e = <-result:
	case <-ctx.Done():
		e = nil
	}
	cancel()
	shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	for _, endpoint := range endpoints {
		if err := endpoint.server.Shutdown(shutdown); err != nil {
			_ = endpoint.server.Close()
		}
	}
	workers.Wait()
	if errors.Is(e, http.ErrServerClosed) || (ctx.Err() != nil && errors.Is(e, context.Canceled)) {
		return nil
	}
	return e
}
func pair(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("pair", flag.ContinueOnError)
	dir := f.String("data", ".coordica-runner", "Runner directory")
	center := f.String("center", "http://127.0.0.1:8080", "Center URL")
	ca := f.String("ca", "", "Trusted center certificate")
	relayFile := relayConfigFlag(f)
	invitation := f.String("invite-file", "", "Owner relay invitation JSON file (- for stdin)")
	codeFile := f.String("code-file", "", "File with one-time pairing code (or read stdin)")
	name := f.String("name", "", "Node name")
	capacity := f.Int("capacity", 2, "Parallel runs, 1 or 2")
	codex := f.String("codex", "", "Codex executable (prefer --tool-executable)")
	claude := f.String("claude", "", "Claude executable (prefer --tool-executable)")
	dsh := f.String("dsh", "", "dsh executable (prefer --tool-executable)")
	toolsFile := f.String("tools-file", "", "Trusted local JSON tool definitions file")
	var toolExecutables executableFlags
	f.Var(&toolExecutables, "tool-executable", "Tool executable override ID=PATH (repeatable)")
	profilePath := f.String("profile", "", "Local bootstrap MCP profile")
	if e := f.Parse(args); e != nil {
		return e
	}
	if f.NArg() != 0 {
		return errors.New("pair takes flags only")
	}
	var raw []byte
	var certPEM string
	var e error
	if supplied(f, "invite-file") {
		invite, err := readRelayInvitation(f, *relayFile, *invitation)
		if err != nil {
			return err
		}
		*center, *name, certPEM, raw = invite.CenterURL, invite.Name, invite.CertificatePEM, []byte(invite.Code)
	} else if *relayFile != "" && *ca == "" {
		return errors.New("relay pairing requires --invite-file or an explicit --ca for the inner Center")
	} else if *codeFile != "" {
		raw, e = os.ReadFile(*codeFile)
	} else {
		raw, e = io.ReadAll(io.LimitReader(os.Stdin, 4096))
	}
	if e != nil {
		return e
	}
	tools, e := loadToolDefinitions(*toolsFile)
	if e != nil {
		return e
	}
	executables := map[string]string{}
	for id, path := range map[string]string{"codex": *codex, "claude": *claude, "dsh": *dsh} {
		if path != "" {
			executables[id] = path
		}
	}
	for id, path := range toolExecutables {
		executables[id] = path
	}
	if *profilePath != "" {
		raw, e := os.ReadFile(*profilePath)
		if e != nil {
			return e
		}
		profile, e := decodeBootstrapProfile(raw)
		if e != nil {
			return e
		}
		if tools == nil {
			tools = profile.Tools
		}
		if *name == "" {
			*name = profile.Name
		}
		for tool, path := range profile.Executables {
			if executables[tool] == "" {
				executables[tool] = path
			}
		}
	}
	caPath, e := pairingCAPath(*ca)
	if e != nil {
		return e
	}
	cfg := runner.Config{DataDir: *dir, Name: *name, TLSCA: caPath, Capacity: *capacity, Executables: executables, Tools: tools}
	if *relayFile == "" {
		cfg.CenterURL = *center
	} else {
		cfg.Relay = &runner.RelayRoute{CenterURL: *center, ConfigFile: *relayFile, CertificatePEM: certPEM}
	}
	r, e := runner.New(cfg)
	if e != nil {
		return e
	}
	if e = r.Register(ctx, strings.TrimSpace(string(raw))); e != nil {
		return e
	}
	fmt.Println("Runner paired:", r.Config().NodeID)
	return nil
}
func ctl(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("ctl", flag.ContinueOnError)
	center := f.String("center", "http://127.0.0.1:8080", "Center URL")
	ca := f.String("ca", "", "Center CA")
	token := f.String("token-file", ".coordica-center/owner.token", "Owner token file")
	method := f.String("method", "GET", "GET or POST")
	path := f.String("path", "state", "API v1 relative path")
	body := f.String("body-file", "", "JSON input file; - reads stdin")
	key := f.String("key", "", "Stable idempotency key (auto-generated when omitted)")
	if e := f.Parse(args); e != nil {
		return e
	}
	if *method != "GET" && *method != "POST" {
		return errors.New("method must be GET or POST")
	}
	raw, e := os.ReadFile(*token)
	if e != nil {
		return e
	}
	client, e := apiclient.New(*center, string(raw), *ca)
	if e != nil {
		return e
	}
	// Preserve duplicate fields and exact numbers for the same HTTP validation
	// as a direct request; decoding into any would silently rewrite both.
	input := json.RawMessage(`{}`)
	if *body != "" {
		var b []byte
		if *body == "-" {
			b, e = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		} else {
			b, e = os.ReadFile(*body)
		}
		if e != nil {
			return e
		}
		if e = json.Unmarshal(b, &input); e != nil {
			return e
		}
	}
	if *key == "" && *method == "POST" {
		*key = app.ID("ctl_")
		fmt.Fprintln(os.Stderr, "Idempotency-Key:", *key)
	}
	result, e := client.Do(ctx, *method, "/api/v1/"+*path, *key, input)
	if e != nil {
		return e
	}
	return printJSON(result)
}
func serveMCP(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("mcp", flag.ContinueOnError)
	chatProfile := f.String("chat-profile", "", "Fixed absolute private limited chat profile")
	bootstrap := f.Bool("bootstrap", false, "Deprecated local-only compatibility mode")
	interaction := f.Bool("interaction", false, "Unified local onboarding and limited interaction")
	hostRole := f.String("host-role", "node", "Trusted local host role: center or node")
	hostConfigPath := f.String("host-config", "", "Trusted fixed center configuration path")
	profile := f.String("profile", "", "Fixed output path for local Runner discovery profile")
	dir := f.String("runner-data", "", "Runner directory (bootstrap defaults to user config directory)")
	id := f.String("run", "", "Assigned Run ID")
	generation := f.Int64("generation", 0, "Run generation")
	toolsFile := f.String("tools-file", "", "Trusted local JSON tool definitions file (local interaction/bootstrap only)")
	var toolExecutables executableFlags
	f.Var(&toolExecutables, "tool-executable", "Tool executable override ID=PATH (local interaction/bootstrap only, repeatable)")
	if e := f.Parse(args); e != nil {
		return e
	}
	if f.NArg() != 0 {
		return errors.New("mcp takes flags only")
	}
	if *hostRole != "node" && *hostRole != "center" {
		return errors.New("host-role must be center or node")
	}
	if *hostRole == "center" || *hostConfigPath != "" {
		if !*interaction || *hostRole != "center" || *hostConfigPath == "" || *bootstrap || *id != "" || *generation != 0 {
			return errors.New("center host requires --interaction --host-role center --host-config and no Run identity")
		}
		return serveCenterInteraction(ctx, *hostConfigPath, *chatProfile, *dir, *profile, *toolsFile, toolExecutables)
	}
	if *chatProfile != "" && !*interaction {
		if *bootstrap || *profile != "" || *dir != "" || *id != "" || *generation != 0 || *toolsFile != "" || len(toolExecutables) > 0 {
			return errors.New("chat profile cannot be combined with bootstrap or Run options")
		}
		selected, e := chatprofile.Load(*chatProfile)
		if e != nil {
			return e
		}
		return (mcp.Chat{API: mcp.ProfileCaller{Path: *chatProfile, CenterURL: selected.CenterURL, TLSCA: selected.TLSCA}}).Serve(ctx, os.Stdin, os.Stdout)
	}
	if *bootstrap || *interaction {
		if *id != "" || *generation != 0 || *bootstrap && *interaction {
			return errors.New("interaction/bootstrap cannot be combined with Run identity or each other")
		}
		tools, e := loadToolDefinitions(*toolsFile)
		if e != nil {
			return e
		}
		if *dir == "" {
			base, e := os.UserConfigDir()
			if e != nil {
				return e
			}
			*dir = filepath.Join(base, "Coordica", "runner")
		}
		absolute, e := filepath.Abs(*dir)
		if e != nil {
			return e
		}
		if *profile == "" {
			*profile = filepath.Join(absolute, "discovery.json")
		}
		local := mcp.Bootstrap{ProfilePath: *profile, DataDir: absolute, Tools: tools, Executables: toolExecutables}
		if *interaction {
			if !filepath.IsAbs(*dir) {
				return errors.New("interaction Runner directory must be absolute")
			}
			if *chatProfile == "" {
				base, err := os.UserConfigDir()
				if err != nil {
					return err
				}
				*chatProfile = filepath.Join(base, "Coordica", "interaction.json")
			}
			if !filepath.IsAbs(*chatProfile) || strings.ContainsAny(*chatProfile, "\x00\r\n") {
				return errors.New("absolute interaction profile required")
			}
			if err := mcp.ValidateProfilePaths(*profile, absolute, *chatProfile); err != nil {
				return err
			}
			local.ChatProfile = *chatProfile
			local.ProvisionChat = func(ctx context.Context) error { return provisionNodeInteraction(ctx, absolute, *chatProfile) }
			return (mcp.Interaction{Bootstrap: local, Chat: mcp.Chat{API: mcp.ProfileCaller{Path: *chatProfile, ExpectedScope: domain.ChatScopeNode, RunnerData: absolute}}}).Serve(ctx, os.Stdin, os.Stdout)
		}
		if err := mcp.ValidateProfilePaths(*profile, absolute, ""); err != nil {
			return err
		}
		return local.Serve(ctx, os.Stdin, os.Stdout)
	}
	if *profile != "" || *toolsFile != "" || len(toolExecutables) > 0 {
		return errors.New("local tool configuration is supported only with --bootstrap or --interaction")
	}
	if *dir == "" {
		*dir = ".coordica-runner"
	}
	if *id == "" || strings.ContainsAny(*id, "/.\\") || *generation <= 0 {
		return errors.New("valid --run and --generation required")
	}
	cfg, e := runner.Load(*dir)
	if e != nil {
		return e
	}
	client, e := cfg.NodeAPI()
	if e != nil {
		return e
	}
	return (mcp.Server{API: client, RunID: *id, Generation: *generation}).Serve(ctx, os.Stdin, os.Stdout)
}
func restore(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("restore", flag.ContinueOnError)
	source := f.String("from", "", "Backup directory")
	target := f.String("data", "", "New center directory")
	if e := f.Parse(args); e != nil {
		return e
	}
	if *source == "" || *target == "" {
		return errors.New("--from and --data required")
	}
	return app.Restore(ctx, *source, *target, gitops.New("git"))
}
func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func decodeBootstrapProfile(raw []byte) (mcp.BootstrapProfile, error) {
	var profile mcp.BootstrapProfile
	if len(raw) > 64<<10 {
		return profile, errors.New("bootstrap profile exceeds 64KiB")
	}
	if err := uniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return profile, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(&profile); e != nil {
		return profile, e
	}
	if d.Decode(new(any)) != io.EOF {
		return profile, errors.New("invalid profile suffix")
	}
	if profile.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		return profile, errors.New("bootstrap profile belongs to a different platform")
	}
	registry, err := runner.LocalRegistry(profile.Tools)
	if err != nil {
		return profile, err
	}
	profile.Executables, err = runner.NormalizeExecutables(registry, profile.Executables)
	if err != nil {
		return profile, err
	}
	for _, path := range profile.Executables {
		if path != "" && !filepath.IsAbs(path) {
			return profile, errors.New("tool paths must be absolute")
		}
	}
	return profile, nil
}

// Executable flags accept identifiers registered on this machine; registration
// itself remains in a trusted local file, never in center or MCP arguments.
type executableFlags map[string]string

func (v *executableFlags) String() string { return "ID=PATH" }
func (v *executableFlags) Set(raw string) error {
	id, path, ok := strings.Cut(raw, "=")
	if !ok || strings.TrimSpace(path) == "" {
		return errors.New("tool executable must be ID=PATH")
	}
	if err := domain.ValidateToolID(id); err != nil {
		return err
	}
	if *v == nil {
		*v = executableFlags{}
	}
	if _, exists := (*v)[id]; exists {
		return fmt.Errorf("duplicate executable override %q", id)
	}
	(*v)[id] = path
	return nil
}

func loadToolDefinitions(path string) ([]agent.Definition, error) {
	if path == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 1<<20+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 1<<20 {
		return nil, errors.New("tool definitions file exceeds 1 MiB")
	}
	if err := uniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return nil, err
	}
	var definitions []agent.Definition
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&definitions); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid tool definitions suffix")
	}
	if definitions == nil {
		return nil, errors.New("tool definitions must be a JSON array")
	}
	if _, err := runner.LocalRegistry(definitions); err != nil {
		return nil, err
	}
	return definitions, nil
}

func doctor(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("doctor", flag.ContinueOnError)
	codexPath := f.Bool("codex-path", false, "Print verified local automatic Windows Codex path for an explicitly migrated launcher")
	toolsFile := f.String("tools-file", "", "Trusted local JSON tool definitions file")
	var overrides executableFlags
	f.Var(&overrides, "tool-executable", "Tool executable override ID=PATH (repeatable)")
	if err := f.Parse(args); err != nil {
		return err
	}
	definitions, err := loadToolDefinitions(*toolsFile)
	if err != nil {
		return err
	}
	registry, err := runner.LocalRegistry(definitions)
	if err != nil {
		return err
	}
	executableMap, err := runner.NormalizeExecutables(registry, overrides)
	if err != nil {
		return err
	}
	if *codexPath {
		if runtime.GOOS != "windows" || len(executableMap) != 0 || *toolsFile != "" {
			return errors.New("codex-path requires Windows automatic discovery without executable overrides")
		}
		cap := registry.Probe(ctx, "codex", "")
		if !cap.Available || cap.ExecutableSource != "appx_store" {
			return errors.New("verified Windows Codex package CLI unavailable")
		}
		fmt.Println(cap.Executable)
		return nil
	}
	return printJSON(registry.Discover(ctx, executableMap))
}

// uniqueJSONKeys validates the trusted local input before typed decoding so
// duplicate definition fields cannot silently replace earlier launch settings.
func uniqueJSONKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, nested := token.(json.Delim)
	if !nested {
		return nil
	}
	seen := map[string]bool{}
	for decoder.More() {
		if delimiter == '{' {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			if !ok {
				return errors.New("JSON object key must be a string")
			}
			if seen[key] {
				return fmt.Errorf("duplicate JSON field %q", key)
			}
			seen[key] = true
		}
		if err := uniqueJSONKeys(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}
