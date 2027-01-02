// Package agent adapts documented programmatic interfaces. A successful run
// is a tool result, never an approval to integrate its code.
package agent

import (
	"context"
	"coordica/internal/networkconfig"
	"coordica/internal/process"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var ErrProtocol = errors.New("invalid or incomplete agent protocol")

type Request struct {
	Tool, Executable, WorkDir, Prompt, ResumeSession, Role string
	Model, ReasoningEffort                                 string
	OutputSchemaPath                                       string
	outputSchema                                           string
	AllowedTools                                           []string
	nativeSandboxMode                                      string
	nativeLaunchEnv                                        []string
	nativeShellProxyArgs                                   []string
	nativeShellProxyKeys                                   map[string]bool
	nativeNetworkProbe                                     bool
}
type Event struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}
type Result struct {
	ExecutionEvidence   *ExecutionFailureEvidence `json:"execution_evidence,omitempty"`
	CommandSucceeded    bool                      `json:"-"`
	SessionID           string                    `json:"session_id"`
	OutputText          string                    `json:"output_text"`
	ExitCode            int                       `json:"exit_code"`
	TreeStopped         bool                      `json:"tree_stopped"`
	ApprovalObservation string                    `json:"approval_observation,omitempty"`
}
type Capability struct {
	DesktopVersion       string        `json:"desktop_version,omitempty"`
	ExecutableSource     string        `json:"executable_source,omitempty"`
	DiscoveryCode        string        `json:"discovery_code,omitempty"`
	DiscoveryTreeUnknown bool          `json:"discovery_tree_unknown,omitempty"`
	Models               []ModelOption `json:"models,omitempty"`
	ModelDiscovery       string        `json:"model_discovery,omitempty"`
	Tool                 string        `json:"tool"`
	Version              string        `json:"version"`
	Executable           string        `json:"executable,omitempty"`
	Protocol             string        `json:"protocol"`
	Installed            bool          `json:"installed,omitempty"`
	Available            bool          `json:"available"`
	Structured           bool          `json:"structured"`
	Resume               bool          `json:"resume"`
	Cancel               bool          `json:"cancel"`
	Review               bool          `json:"review"`
	ReadOnly             bool          `json:"read_only"`
	Verified             bool          `json:"verified"`
	Approvals            string        `json:"approvals"`
	Detail               string        `json:"detail"`
}

func Probe(ctx context.Context, tool, executable string) Capability {
	return DefaultRegistry().Probe(ctx, tool, executable)
}

func Execute(ctx context.Context, req Request, onEvent func(Event)) (Result, error) {
	return DefaultRegistry().Execute(ctx, req, onEvent)
}

func (r *Registry) Execute(ctx context.Context, req Request, onEvent func(Event)) (res Result, execErr error) {
	if err := ctx.Err(); err != nil {
		return Result{ExitCode: -1}, err
	}
	def, found := r.Resolve(req.Tool)
	if !found {
		return Result{ExitCode: -1}, errors.New("unregistered agent tool")
	}
	req.Tool = def.ID
	// The actual Windows launch can fail before a JSONL process exists.
	// Keep that origin distinct from a later formal command/tool failure.
	if runtime.GOOS == "windows" && def.Protocol == ProtocolCodex {
		defer func() {
			if execErr != nil && res.ExecutionEvidence == nil {
				res.ExecutionEvidence = executionResultEvidence(req, res, execErr, "basic_preflight", "basic_preflight")
			}
		}()
	}
	if _, err := networkconfig.ResolveLocal(networkconfig.Model); err != nil {
		return Result{ExitCode: -1, TreeStopped: true}, errors.New("invalid local model network configuration")
	}
	if req.OutputSchemaPath != "" && def.Protocol != ProtocolCodex && def.Protocol != ProtocolClaude {
		return Result{ExitCode: -1}, errors.New("registered protocol does not support output schemas")
	}
	if req.OutputSchemaPath != "" && def.Protocol == ProtocolClaude {
		var err error
		req.outputSchema, err = readClaudeSchema(req.OutputSchemaPath)
		if err != nil {
			return Result{ExitCode: -1}, err
		}
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return Result{ExitCode: -1}, errors.New("prompt is required")
	}
	if len(req.Prompt) > 8<<20 {
		return Result{ExitCode: -1}, errors.New("agent prompt exceeds 8 MiB")
	}
	if req.WorkDir == "" {
		return Result{ExitCode: -1}, errors.New("fixed working directory is required")
	}
	if req.ResumeSession != "" && !def.Resume {
		return Result{ExitCode: -1}, errors.New("registered tool does not support resume")
	}
	if isReview(req) && !def.Review {
		return Result{ExitCode: -1}, errors.New("registered tool does not support independent review")
	}
	dir, err := filepath.Abs(req.WorkDir)
	if err != nil {
		return Result{ExitCode: -1}, err
	}
	req.WorkDir = dir
	if def.Protocol == ProtocolPi && req.ResumeSession != "" {
		if err := validatePiResume(req); err != nil {
			return Result{ExitCode: -1}, err
		}
	}
	resolution := r.resolveLocalExecutableContext(ctx, def, req.Executable, true)
	if resolution.Path == "" {
		if runtime.GOOS == "windows" && def.Protocol == ProtocolCodex {
			return Result{ExitCode: -1, TreeStopped: !resolution.TreeUnknown}, preflightFailure("windows_execution_unready", !resolution.TreeUnknown).executionError()
		}
		err = errors.New(resolution.Detail)
		if resolution.TreeUnknown {
			err = errors.Join(err, process.ErrTreeNotStopped)
		}
		return Result{ExitCode: -1, TreeStopped: !resolution.TreeUnknown}, err
	}
	req.Executable = resolution.Path
	if err = verifyResolvedCodex(ctx, def, resolution); err != nil {
		stopped := !errors.Is(err, process.ErrTreeNotStopped)
		return Result{ExitCode: -1, TreeStopped: stopped}, preflightFailure("windows_execution_unready", stopped).executionError()
	}
	if runtime.GOOS == "windows" && def.Protocol == ProtocolCodex {
		mode, err := validateWindowsLeaderSandbox()
		if err != nil {
			report := preflightFailure("windows_sandbox_config", true)
			return Result{ExitCode: -1, TreeStopped: true}, report.executionError()
		}
		// The actual execution and probe share one captured process environment
		// and one explicitly selected native sandbox, not separate defaults.
		req.nativeSandboxMode = mode
		if err = isolatedSandboxProxy(&req); err != nil {
			return Result{ExitCode: -1, TreeStopped: true}, preflightFailure("windows_sandbox_proxy_config", true).executionError()
		}
		if !nativeCodexLaunchContract(def, req) {
			report := preflightFailure("windows_sandbox_config", true)
			return Result{ExitCode: -1, TreeStopped: true}, report.executionError()
		}
		report := probeWindowsExecutionSandbox(ctx, req, mode)
		if onEvent != nil {
			emit(onEvent, "execution.basic_preflight", report)
		}
		if !report.Ready {
			return Result{ExitCode: -1, TreeStopped: report.TreeStopped}, report.executionError()
		}
	}
	if err := r.validateExecutionOptions(ctx, def, req); err != nil {
		return Result{ExitCode: -1}, err
	}
	if def.MinimumVersion != "" {
		capability := r.Probe(ctx, def.ID, req.Executable)
		if !capability.Available {
			if err := ctx.Err(); err != nil {
				return Result{ExitCode: -1}, err
			}
			return Result{ExitCode: -1}, errors.New(capability.Detail)
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{ExitCode: -1}, err
	}
	if onEvent == nil {
		onEvent = func(Event) {}
	}
	switch def.Protocol {
	case ProtocolACP:
		return executeACP(ctx, def, req, onEvent)
	case ProtocolPi:
		return executePi(ctx, def, req, onEvent)
	default:
		return executeJSONL(ctx, def, req, onEvent)
	}
}

// Kept for old local adapter tests. Execution itself resolves registrations.
func commandArgs(req Request) []string {
	def, _ := DefaultRegistry().Resolve(req.Tool)
	return launchArgs(def, req)
}

func sanitize(raw []byte) json.RawMessage {
	return sanitizeWithSecrets(raw, knownSecrets())
}

// SanitizeEvent also removes literal known model, publication and additional
// caller-supplied secrets from string values. Arbitrary unknown secrets in a
// repository or natural-language output still require private log storage.
func SanitizeEvent(event Event, secrets ...string) Event {
	secrets = append(knownSecrets(), secrets...)
	return Event{Type: redactText(event.Type, secrets), Data: sanitizeWithSecrets(event.Data, secrets)}
}
func knownSecrets() []string {
	values := networkconfig.SecretValues()
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if ok && value != "" && (strings.HasSuffix(key, "_TOKEN") || strings.HasSuffix(key, "_API_KEY") || key == "COORDICA_GIT_AUTHORIZATION" ||
			key == "HTTP_PROXY" || key == "HTTPS_PROXY" || key == "ALL_PROXY" || strings.HasPrefix(key, "COORDICA_") && (strings.HasSuffix(key, "_HTTP_PROXY") || strings.HasSuffix(key, "_HTTPS_PROXY") || strings.HasSuffix(key, "_ALL_PROXY")) || key == "NO_PROXY" && value != "*") {
			values = append(values, value)
		}
	}
	return values
}
func redactText(text string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	return text
}

func sanitizeWithSecrets(raw []byte, secrets []string) json.RawMessage {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for key, item := range x {
				lower := strings.ToLower(key)
				switch lower {
				case "authorization", "api_key", "apikey", "token", "access_token", "refresh_token", "password", "secret":
					x[key] = "[redacted]"
				default:
					x[key] = walk(item)
				}
			}
		case []any:
			for i, item := range x {
				x[i] = walk(item)
			}
		case string:
			return redactText(x, secrets)
		}
		return v
	}
	value = walk(value)
	data, _ := json.Marshal(value)
	return data
}

// Preserve official model authentication but do not inject publication or
// center authority into an agent process. This is credential hygiene in a
// private development environment, not a sandbox against an owner-level tool.
func developmentEnv() []string {
	profile, _ := networkconfig.ResolveLocal(networkconfig.Model)
	return developmentEnvWithProfile(profile)
}

func developmentEnvWithProfile(profile map[string]string) []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		publicationToken := (strings.HasPrefix(key, "GH_") || strings.HasPrefix(key, "GITHUB_") || strings.HasPrefix(key, "GITLAB_")) && strings.Contains(key, "TOKEN")
		if publicationToken || key == "SSH_AUTH_SOCK" || key == "SSH_AGENT_PID" || strings.HasPrefix(key, "GIT_") || strings.HasPrefix(key, "COORDICA_") {
			continue
		}
		env = append(env, entry)
	}
	return networkconfig.ChildEnvironment(append(env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"), profile)
}

func emit(onEvent func(Event), kind string, data any) {
	raw, _ := json.Marshal(data)
	onEvent(Event{Type: kind, Data: sanitize(raw)})
}

func rpcError(raw json.RawMessage) error { return fmt.Errorf("ACP request failed: %s", sanitize(raw)) }

// Leader gets only CLI/platform essentials, standard proxy transport settings
// and official model authentication.
// Arbitrarily named owner/publication tokens are not forwarded to planning.
func executionEnv(req Request) []string {
	if req.nativeLaunchEnv != nil {
		return append([]string(nil), req.nativeLaunchEnv...)
	}
	profile, _ := networkconfig.ResolveLocal(networkconfig.Model)
	return executionEnvWithProfile(req, profile)
}

func executionEnvWithProfile(req Request, profile map[string]string) []string {
	if req.Role != "leader" {
		return developmentEnvWithProfile(profile)
	}
	allowed := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SYSTEMROOT": true, "WINDIR": true,
		"TMPDIR": true, "TMP": true, "TEMP": true, "LANG": true, "LC_ALL": true,
		"USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true, "PROGRAMDATA": true, "COMSPEC": true, "PATHEXT": true,
		"CODEX_HOME": true, "XDG_CONFIG_HOME": true, "OPENAI_API_KEY": true,
		"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true, "ANTHROPIC_BASE_URL": true,
		"CLAUDE_CONFIG_DIR": true, "DSH_HOME": true, "DEEPSEEK_API_KEY": true,
		"PI_CODING_AGENT_DIR": true, "KIMI_CODE_HOME": true,
		"ANTHROPIC_MODEL": true, "ANTHROPIC_DEFAULT_OPUS_MODEL": true,
		"ANTHROPIC_DEFAULT_SONNET_MODEL": true, "ANTHROPIC_DEFAULT_HAIKU_MODEL": true,
		"HTTPS_PROXY": true, "HTTP_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true,
	}
	env := []string{}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if allowed[strings.ToUpper(key)] {
			env = append(env, entry)
		}
	}
	return networkconfig.ChildEnvironment(append(env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"), profile)
}
