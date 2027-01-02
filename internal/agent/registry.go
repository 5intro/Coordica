package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"coordica/internal/process"
)

const (
	ProtocolCodex  = "codex-jsonl"
	ProtocolClaude = "claude-stream-json"
	ProtocolACP    = "acp"
	ProtocolPi     = "pi-rpc"
)

// Definition is trusted local launch configuration, never a command supplied
// by a center task. Protocol selects a shared driver; ID is only an identity.
// Argument templates are literal argv entries, not shell expressions.
type Definition struct {
	ID              string   `json:"id"`
	Aliases         []string `json:"aliases,omitempty"`
	Executables     []string `json:"executables"`
	VersionArgs     []string `json:"version_args,omitempty"`
	Protocol        string   `json:"protocol"`
	StartArgs       []string `json:"start_args,omitempty"`
	DevelopmentArgs []string `json:"development_args,omitempty"`
	ReviewArgs      []string `json:"review_args,omitempty"`
	ResumeArgs      []string `json:"resume_args,omitempty"`
	PromptArgs      []string `json:"prompt_args,omitempty"`
	Resume          bool     `json:"resume"`
	Cancel          bool     `json:"cancel"`
	Review          bool     `json:"review"`
	ReadOnly        bool     `json:"read_only"`
	Approvals       string   `json:"approvals"`
	ResumeMethod    string   `json:"resume_method,omitempty"`
	CloseMethod     string   `json:"close_method,omitempty"`
	ReviewMode      string   `json:"review_mode,omitempty"`
	AuthMethod      string   `json:"auth_method,omitempty"`
	MinimumVersion  string   `json:"minimum_version,omitempty"`
	CommitMode      string   `json:"commit_mode,omitempty"`
}

type Registry struct {
	mu                   sync.RWMutex
	definitions          []Definition
	names                map[string]int
	modelMu              sync.Mutex
	modelCache           map[string]modelCacheEntry
	modelReads           map[string]chan struct{}
	dshDesktopCandidates func() []string
	codexAppxQuery       func(context.Context) codexPackageObservation
	codexPackageCache    codexPackageCache
}

var windowsCodexVersion = regexp.MustCompile(`(?i)^codex-cli +v?[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.+-]{1,96})?$`)

var windowsDSHVersion = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z ]{0,32} +)?v?(\d+\.\d+\.\d+(?:[-+][A-Za-z0-9.+-]{1,96})?)$`)

var validID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func NewRegistry(definitions ...Definition) (*Registry, error) {
	r := &Registry{names: map[string]int{}}
	for _, definition := range definitions {
		if err := r.Register(definition); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// DefaultRegistry returns a fresh registry. Local extensions cannot change
// another Runner's defaults or a later bootstrap request.
func DefaultRegistry() *Registry {
	r, err := NewRegistry(BuiltinDefinitions()...)
	if err != nil {
		panic(err)
	}
	return r
}

func (r *Registry) Register(def Definition) error {
	if !validID.MatchString(def.ID) {
		return errors.New("invalid tool ID")
	}
	if def.CommitMode != "" && def.CommitMode != "agent" && def.CommitMode != "runner" {
		return errors.New("commit mode must be agent or runner")
	}
	if def.Protocol != ProtocolCodex && def.Protocol != ProtocolClaude && def.Protocol != ProtocolACP && def.Protocol != ProtocolPi {
		return fmt.Errorf("unsupported protocol driver %q", def.Protocol)
	}
	if len(def.Executables) == 0 {
		return errors.New("at least one executable candidate is required")
	}
	if def.ReadOnly && !def.Review {
		return errors.New("read-only restriction requires review capability")
	}
	if def.MinimumVersion != "" && !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(def.MinimumVersion) {
		return errors.New("minimum version must be a numeric major.minor.patch")
	}
	if def.Protocol == ProtocolPi && (def.MinimumVersion == "" || !versionAtLeast(def.MinimumVersion, "1.1.0")) {
		return errors.New("pi RPC requires a protocol baseline of at least 1.1.0")
	}
	if def.Resume && def.Protocol != ProtocolACP && len(def.ResumeArgs) == 0 {
		return errors.New("resume capability requires explicit resume arguments")
	}
	if def.Protocol != ProtocolACP && (def.ResumeMethod != "" || def.CloseMethod != "" || def.ReviewMode != "" || def.AuthMethod != "") {
		return errors.New("ACP session methods require the ACP driver")
	}
	if def.Protocol == ProtocolACP && def.Resume && def.ResumeMethod != "session/load" && def.ResumeMethod != "session/resume" {
		return errors.New("ACP resume requires an explicit supported resume method")
	}
	if def.CloseMethod != "" && def.CloseMethod != "session/close" {
		return errors.New("unsupported ACP close method")
	}
	for _, values := range [][]string{def.Executables, def.VersionArgs, def.StartArgs, def.DevelopmentArgs, def.ReviewArgs, def.ResumeArgs, def.PromptArgs} {
		for _, value := range values {
			if value == "" || strings.IndexByte(value, 0) >= 0 {
				return errors.New("empty or NUL launch argument")
			}
			if strings.ContainsAny(value, "{}") && value != "{session}" && value != "{allowed_tools}" {
				return errors.New("unsupported argument template")
			}
		}
	}
	if len(def.VersionArgs) == 0 {
		def.VersionArgs = []string{"--version"}
	}
	names := append([]string{def.ID}, def.Aliases...)
	seen := map[string]bool{}
	for _, name := range names {
		if !validID.MatchString(name) || seen[name] {
			return errors.New("invalid or duplicate tool alias")
		}
		seen[name] = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		if _, found := r.names[name]; found {
			return fmt.Errorf("tool identity %q is already registered", name)
		}
	}
	for _, name := range names {
		r.names[name] = len(r.definitions)
	}
	r.definitions = append(r.definitions, cloneDefinition(def))
	return nil
}

func cloneDefinition(def Definition) Definition {
	def.Aliases = append([]string(nil), def.Aliases...)
	def.Executables = append([]string(nil), def.Executables...)
	def.VersionArgs = append([]string(nil), def.VersionArgs...)
	def.StartArgs = append([]string(nil), def.StartArgs...)
	def.DevelopmentArgs = append([]string(nil), def.DevelopmentArgs...)
	def.ReviewArgs = append([]string(nil), def.ReviewArgs...)
	def.ResumeArgs = append([]string(nil), def.ResumeArgs...)
	def.PromptArgs = append([]string(nil), def.PromptArgs...)
	return def
}

func (r *Registry) Resolve(id string) (Definition, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	i, ok := r.names[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return Definition{}, false
	}
	return cloneDefinition(r.definitions[i]), true
}

func (r *Registry) Definitions() []Definition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	defs := make([]Definition, len(r.definitions))
	for i, def := range r.definitions {
		defs[i] = cloneDefinition(def)
	}
	return defs
}

// Probe is version-only discovery. Declared protocol capabilities are not a
// certification of authentication, installed protocol version, or OS support.
func (r *Registry) Probe(ctx context.Context, tool, executable string) Capability {
	def, found := r.Resolve(tool)
	c := Capability{Tool: strings.ToLower(strings.TrimSpace(tool))}
	if !found {
		c.Detail = "unregistered tool"
		return c
	}
	c.Tool, c.Protocol, c.Resume, c.Cancel, c.Review, c.ReadOnly, c.Approvals = def.ID, def.Protocol, def.Resume, def.Cancel, def.Review, def.ReadOnly, def.Approvals
	resolution := r.resolveLocalExecutableContext(ctx, def, executable, false)
	c.ExecutableSource, c.DiscoveryCode = resolution.Source, resolution.Code
	c.DesktopVersion, c.Installed, c.DiscoveryTreeUnknown = resolution.DesktopVersion, resolution.Installed, resolution.TreeUnknown
	if resolution.Path == "" {
		c.Detail = resolution.Detail
		return c
	}
	path := resolution.Path
	c.Executable = path
	c.Installed = true
	if ctx.Err() != nil {
		c.DiscoveryCode = "version_failed"
		c.Detail = "tool discovery canceled; catalog incomplete"
		return c
	}
	// Re-resolve a changed registered package once, but only after a known
	// stopped version process; never retry the same arbitrary failed program.
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	out, result, err := process.Collect(probeCtx, process.Spec{Executable: path, Args: def.VersionArgs, Env: developmentEnv()}, 16<<10)
	cancel()
	if resolution.Source == "appx_store" && !errors.Is(err, process.ErrTreeNotStopped) && (result.TreeStopped || result.ExitCode == -1) &&
		(err != nil || result.ExitCode != 0 || !windowsCodexVersion.MatchString(strings.TrimSpace(string(out)))) && ctx.Err() == nil {
		next := r.resolveLocalExecutableContext(ctx, def, executable, true)
		if next.TreeUnknown {
			c.DiscoveryTreeUnknown = true
			c.Available = false
			c.Detail = next.Detail
			c.DiscoveryCode = next.Code
			return c
		}
		if next.Path != "" && !strings.EqualFold(next.Path, path) && next.Source == "appx_store" {
			resolution = next
			path = next.Path
			c.Executable = path
			c.DesktopVersion = next.DesktopVersion
			second, cancel := context.WithTimeout(ctx, 10*time.Second)
			out, result, err = process.Collect(second, process.Spec{Executable: path, Args: def.VersionArgs, Env: developmentEnv()}, 16<<10)
			cancel()
		}
	}
	if errors.Is(err, process.ErrTreeNotStopped) {
		c.DiscoveryTreeUnknown = true
	}
	if errors.Is(err, process.ErrUnsafeBatchCommand) {
		c.DiscoveryCode = "path_unsupported"
		c.Detail = "Windows batch installation path is unsupported; use a path without shell metacharacters or a native .exe"
		return c
	}
	if err != nil || result.ExitCode != 0 || !result.TreeStopped {
		c.DiscoveryCode = "version_failed"
		c.Detail = "version preflight failed"
		return c
	}

	c.Version = redactText(strings.TrimSpace(string(out)), knownSecrets())
	if runtime.GOOS == "windows" && def.ID == "dsh" {
		// Retain only canonical version metadata, never arbitrary CLI output.
		match := windowsDSHVersion.FindStringSubmatch(c.Version)
		if len(match) != 2 {
			c.Version = ""
		} else {
			c.Version = match[1]
		}
	}
	if (resolution.Source == "appx_store" || resolution.Source == "signed_path") && !windowsCodexVersion.MatchString(c.Version) {
		c.Version = ""
	}
	if c.Version == "" {
		c.DiscoveryCode = "version_failed"
		c.Detail = "version preflight returned no version"
		return c
	}
	if def.MinimumVersion != "" && !versionAtLeast(c.Version, def.MinimumVersion) {
		c.DiscoveryCode = "version_failed"
		c.Detail = "installed version is older than the registered protocol baseline " + def.MinimumVersion
		return c
	}
	c.Available, c.Structured = true, true
	c.Detail = "version detected; protocol/capabilities declared by local registration; authentication and OS/tool execution not certified"
	if resolution.Code == "startup_environment_stale" {
		c.Detail = resolution.Detail + "; version detected, ACP validation pending"
	}
	return c
}

func launchArgs(def Definition, req Request) []string {
	args := append([]string(nil), def.StartArgs...)
	if req.Role == "leader" && def.Protocol == ProtocolCodex && strings.HasPrefix(req.Prompt, "COORDICA_INITIALIZATION_V1\nPUBLIC_RESEARCH_NEW_PROJECT\n") {
		args = append([]string{"--search"}, args...)
	}
	if def.Protocol == ProtocolCodex {
		model := req.Model
		if model == "" {
			model = "gpt-6.1-sol"
		}
		args = append(args, "--ignore-user-config", "--disable", "multi_agent", "--model", model)
		if runtime.GOOS == "windows" {
			mode := req.nativeSandboxMode
			if mode == "" {
				mode = windowsLeaderSandbox()
			}
			args = append(args, windowsNativeConfigArgs(req, mode)...)
		}
		if req.ReasoningEffort != "" {
			args = append(args, "--config", "model_reasoning_effort="+codexEffortValue(req.Executable, req.ReasoningEffort))
		}
		if req.OutputSchemaPath != "" {
			args = append(args, "--output-schema", req.OutputSchemaPath)
		}
	}
	if def.Protocol == ProtocolClaude {
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if req.ReasoningEffort != "" {
			args = append(args, "--effort", req.ReasoningEffort)
		}
	}
	if def.Protocol == ProtocolClaude && req.outputSchema != "" {
		args = append(args, "--json-schema", req.outputSchema)
	}
	if req.Role == "leader" && def.Protocol == ProtocolCodex {
		args = append(args, "--skip-git-repo-check", "--ephemeral")
	}
	if isReview(req) {
		args = append(args, def.ReviewArgs...)
	} else {
		args = append(args, def.DevelopmentArgs...)
	}
	if req.ResumeSession != "" {
		args = append(args, def.ResumeArgs...)
	}
	args = append(args, def.PromptArgs...)
	tools := req.AllowedTools
	if len(tools) == 0 {
		tools = []string{"Read", "Glob", "Grep"}
	}
	for i, value := range args {
		switch value {
		case "{session}":
			args[i] = req.ResumeSession
		case "{allowed_tools}":
			args[i] = strings.Join(tools, ",")
		}
	}
	return args
}

// The root --ask-for-approval flag is retained for compatibility, but some
// Codex exec dispatchers do not forward it to the subcommand. Explicit CLI
// config is still subject to upstream managed constraints; never changes the
// existing noninteractive, sandbox-limited contract.
func windowsNativeConfigArgs(req Request, mode string) []string {
	args := []string{"--config", "windows.sandbox=" + codexEffortValue(req.Executable, mode),
		"--config", "approval_policy=" + codexEffortValue(req.Executable, "never")}
	return append(args, req.nativeShellProxyArgs...)
}

func codexEffortValue(executable, effort string) string {
	if runtime.GOOS == "windows" && effortID.MatchString(effort) {
		switch strings.ToLower(filepath.Ext(executable)) {
		case ".cmd", ".bat":
			// The validated catalog ID needs no TOML escape sequences. A literal
			// string preserves its value through the restricted cmd argv boundary.
			return "'" + effort + "'"
		}
	}
	return strconv.Quote(effort)
}

func isReview(req Request) bool {
	return req.Role == "review" || req.Role == "reviewer" || req.Role == "leader"
}

// Desktop bundles can ship a CLI without registering it on a background
// service's PATH. Only explicit CLI locations are candidates, never the GUI.
func macAppExecutables(commands []string, relativeCLI string) []string {
	if runtime.GOOS != "darwin" {
		return commands
	}
	candidates := append([]string(nil), commands...)
	candidates = append(candidates, filepath.Join("/Applications", relativeCLI))
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "Applications", relativeCLI))
	}
	return candidates
}

// BuiltinDefinitions is the only built-in tool list. New compatible tools use
// Register rather than changing discovery, task validation, or scheduling.
func BuiltinDefinitions() []Definition {
	return []Definition{
		{ID: "codex", CommitMode: "runner", Executables: macAppExecutables([]string{"codex"}, "ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"), Protocol: ProtocolCodex, StartArgs: []string{"--ask-for-approval", "never", "exec", "--json"}, DevelopmentArgs: []string{"--sandbox", "workspace-write"}, ReviewArgs: []string{"--sandbox", "read-only"}, ResumeArgs: []string{"resume", "{session}"}, PromptArgs: []string{"--", "-"}, Resume: true, Cancel: true, Review: true, ReadOnly: true, Approvals: "no interactive approval; sandbox-limited execution"},
		{ID: "claude", Aliases: []string{"claude-code"}, Executables: []string{"claude"}, Protocol: ProtocolClaude, StartArgs: []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "dontAsk"}, DevelopmentArgs: []string{"--allowedTools", "{allowed_tools}"}, ReviewArgs: []string{"--allowedTools", "Read,Glob,Grep", "--tools", "Read,Glob,Grep"}, ResumeArgs: []string{"--resume", "{session}"}, Resume: true, Cancel: true, Review: true, ReadOnly: true, Approvals: "dontAsk with explicit tool allow rules; native Windows has no built-in sandbox"},
		{ID: "dsh", CommitMode: "runner", Aliases: []string{"deepseek-harness"}, Executables: macAppExecutables([]string{"dsh"}, "DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh"), Protocol: ProtocolACP, StartArgs: []string{"--profile", "acp"}, Resume: true, ResumeMethod: "session/resume", CloseMethod: "session/close", Cancel: true, Review: true, Approvals: "unverifiable ACP permission requests are rejected; no native read-only sandbox"},
		{ID: "cursor", CommitMode: "runner", Aliases: []string{"cursor-agent"}, Executables: []string{"cursor-agent", "agent"}, Protocol: ProtocolACP, StartArgs: []string{"acp"}, Resume: true, ResumeMethod: "session/load", AuthMethod: "cursor_login", ReviewMode: "ask", Cancel: true, Review: true, ReadOnly: true, Approvals: "ACP permissions are denied unless independently verifiable; review requires advertised ask mode"},
		{ID: "kimi", CommitMode: "runner", Aliases: []string{"kimi-code", "kimicode"}, Executables: []string{"kimi"}, Protocol: ProtocolACP, StartArgs: []string{"acp"}, Resume: true, ResumeMethod: "session/load", CloseMethod: "session/close", Cancel: true, Review: true, Approvals: "unverifiable ACP permission requests are rejected; no native read-only sandbox"},
		{ID: "pi", Executables: []string{"pi"}, Protocol: ProtocolPi, StartArgs: []string{"--mode", "rpc"}, Resume: true, ResumeArgs: []string{"--session", "{session}"}, MinimumVersion: "1.1.0", Cancel: true, Review: true, ReviewArgs: []string{"--tools", "read,grep,find,ls", "--no-extensions", "--no-skills", "--no-prompt-templates", "--no-mcp"}, ReadOnly: true, Approvals: "developer tools use local authenticated policy; review removes write and execution tools and extensions"},
	}
}

// For package-following launches verify the exact resolved executable, not a
// fresh arbitrary PATH entry. Explicit local custom launchers keep their
// previously configured protocol and arguments.
func verifyResolvedCodex(ctx context.Context, def Definition, res LocalExecutableResolution) error {
	if res.Source != "appx_store" && res.Source != "signed_path" {
		return nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, st, err := process.Collect(probeCtx, process.Spec{Executable: res.Path, Args: def.VersionArgs, Env: developmentEnv()}, 16<<10)
	if errors.Is(err, process.ErrTreeNotStopped) {
		return process.ErrTreeNotStopped
	}
	if err != nil || !st.TreeStopped || st.ExitCode != 0 || !windowsCodexVersion.MatchString(strings.TrimSpace(string(raw))) {
		return errors.New("registered Codex package CLI version preflight failed")
	}
	return nil
}
