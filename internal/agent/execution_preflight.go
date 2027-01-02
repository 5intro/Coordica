package agent

import (
	"context"
	"coordica/internal/process"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
)

// ExecutionPreflight describes a bounded Windows Codex native sandbox probe,
// not a certification of agent authentication or unrestricted OS access.
// No raw command output, proxy address, or credential is included.
type ExecutionPreflight struct {
	Applicable               bool   `json:"applicable"`
	Ready                    bool   `json:"ready"`
	TreeStopped              bool   `json:"tree_stopped"`
	Code                     string `json:"code"`
	Detail                   string `json:"detail"`
	Mode                     string `json:"mode,omitempty"`
	Profile                  string `json:"profile,omitempty"`
	ProxyConfigured          bool   `json:"proxy_configured"`
	ProxyVisible             bool   `json:"proxy_visible"`
	ReadVerified             bool   `json:"read_verified"`
	WriteVerified            bool   `json:"write_verified"`
	ReadOnlyVerified         bool   `json:"read_only_verified"`
	ProxyInheritanceComplete bool   `json:"proxy_inheritance_complete"`
	NetworkState             string `json:"network_state,omitempty"`
	// Caller cancellation is not an environment failure and is never serialized.
	callerErr error
}

var ErrExecutionPreflight = errors.New("execution environment preflight failed")
var ErrExecutionCommandDenied = errors.New("agent command was denied by approval or native sandbox")
var ErrExecutionNetwork = errors.New("agent execution reported a network or firewall failure")
var ErrExecutionStartupEncoding = errors.New("agent startup reported an invalid script encoding or command format")

type ExecutionPreflightError struct {
	Code        string `json:"code"`
	Detail      string `json:"detail"`
	TreeStopped bool   `json:"tree_stopped"`
}

func (e *ExecutionPreflightError) Error() string { return e.Detail }
func (e *ExecutionPreflightError) Unwrap() []error {
	return []error{ErrExecutionPreflight, ErrWindowsLeaderSandbox}
}

// ExecutionFailureCode exposes only a finite, stable classification.
func ExecutionFailureCode(err error) string {
	var preflight *ExecutionPreflightError
	switch {
	case errors.As(err, &preflight):
		return preflight.Code
	case errors.Is(err, ErrExecutionCommandDenied):
		return "windows_command_denied"
	case errors.Is(err, ErrExecutionNetwork):
		return "windows_network"
	case errors.Is(err, ErrExecutionStartupEncoding), errors.Is(err, process.ErrUnsafeBatchCommand):
		return "windows_startup_encoding"
	case errors.Is(err, ErrWindowsLeaderSandbox):
		return "windows_sandbox_probe_failed"
	default:
		return ""
	}
}

// ExecutionFailureDetail is a fixed, shareable description of a classified
// local execution failure. Never publish underlying command/proxy output.
func ExecutionFailureDetail(err error, stopped bool) string {
	code := ExecutionFailureCode(err)
	if code == "" {
		return ""
	}
	return code + ": " + preflightFailure(code, stopped).Detail
}

func Preflight(ctx context.Context, req Request) ExecutionPreflight {
	return DefaultRegistry().Preflight(ctx, req)
}

// Preflight receives an existing caller-owned disposable work directory.
// The actual Execute entry point independently probes the actual work directory.
func (r *Registry) Preflight(ctx context.Context, req Request) ExecutionPreflight {
	def, found := r.Resolve(req.Tool)
	if runtime.GOOS != "windows" || found && def.Protocol != ProtocolCodex {
		return ExecutionPreflight{Ready: true, TreeStopped: true}
	}
	if !found {
		return preflightFailure("windows_execution_unready", true)
	}
	if err := ctx.Err(); err != nil {
		return canceledPreflight(err, true)
	}
	if req.WorkDir == "" {
		return preflightFailure("windows_execution_unready", true)
	}
	dir, err := filepath.Abs(req.WorkDir)
	if err != nil {
		return preflightFailure("windows_execution_unready", true)
	}
	req.WorkDir = dir
	resolution := r.resolveLocalExecutableContext(ctx, def, req.Executable, true)
	if resolution.Path == "" {
		return preflightFailure("windows_execution_unready", !resolution.TreeUnknown)
	}
	req.Executable = resolution.Path
	if err = verifyResolvedCodex(ctx, def, resolution); err != nil {
		return preflightFailure("windows_execution_unready", !errors.Is(err, process.ErrTreeNotStopped))
	}
	req.Tool = def.ID
	mode, err := validateWindowsLeaderSandbox()
	if err != nil {
		return preflightFailure("windows_sandbox_config", true)
	}
	req.nativeSandboxMode = mode
	if err = isolatedSandboxProxy(&req); err != nil {
		return preflightFailure("windows_sandbox_proxy_config", true)
	}
	if !nativeCodexLaunchContract(def, req) {
		return preflightFailure("windows_sandbox_config", true)
	}
	return probeWindowsExecutionSandbox(ctx, req, mode)
}
func preflightFailure(code string, stopped bool) ExecutionPreflight {
	detail := map[string]string{
		"windows_helper_canceled":          "正式执行的 Windows 原生沙箱辅助程序启动被取消；请本机核对系统提示后执行正式诊断，不自动提升权限。",
		"windows_helper_timeout":           "正式执行的 Windows 原生沙箱辅助程序初始化超时；请核对本机状态及原进程停止证据，不自动提升权限。",
		"windows_helper_init_failed":       "正式执行的 Windows 原生沙箱辅助程序初始化失败；请核对本机沙箱与当前代理配置，不关闭隔离。",
		"windows_command_not_started":      "正式执行的内部命令返回负退出状态，未取得成功启动与执行证据；外层退出成功不代表业务成功。",
		"windows_approval_policy_mismatch": "正式执行报告的生效审批策略与预期 never 不一致；已停止并等待本机核对。",

		"windows_sandbox_proxy_config":       "沙箱独立代理配置不受支持；请核对无凭据的本机代理设置，不关闭隔离。",
		"windows_command_denied":             "Windows 原生隔离命令被拒绝，请核对本机审批与隔离配置。",
		"windows_sandbox_config":             "Windows 原生沙箱配置无效；请由本机管理员核实已安装的 elevated 或 unelevated 实现。",
		"windows_sandbox_probe_failed":       "Windows 原生沙箱预检未通过；请核实已安装的 Codex 沙箱及当前工作目录，不要关闭沙箱或自动提升权限。",
		"windows_sandbox_read_failed":        "Windows 原生沙箱未能回读隔离随机文件；请核对本机沙箱和工作目录。",
		"windows_sandbox_write_failed":       "Windows 工作区写入预检失败；请核对本机原生沙箱及工作目录，保留任务授权范围。",
		"windows_sandbox_readonly_violation": "Windows 只读隔离预检未能证明写入受阻；已停止执行。",
		"windows_startup_encoding":           "Windows 启动命令或固定探测脚本编码失败；请核对 CLI 入口和安装路径。",
		"windows_network":                    "Windows 沙箱网络/代理环境未就绪；请管理员核实本机代理、防火墙及受信网络配置。",
		"windows_execution_unready":          "Windows 执行环境未就绪；请核对本机已安装的 Codex 和隔离工作目录。",
	}[code]
	if detail == "" {
		code = "windows_execution_unready"
		detail = "Windows 执行环境未就绪。"
	}
	if !stopped {
		detail = "原预检进程树停止尚未确认；不要再次派发。"
	}
	return ExecutionPreflight{Applicable: true, TreeStopped: stopped, Code: code, Detail: detail}
}

func canceledPreflight(err error, stopped bool) ExecutionPreflight {
	report := ExecutionPreflight{Applicable: true, TreeStopped: stopped, Detail: err.Error(), callerErr: err}
	if !stopped {
		report.Detail = "原预检进程树停止尚未确认；不要再次派发。"
	}
	return report
}

func (report ExecutionPreflight) executionError() error {
	if report.callerErr != nil {
		if !report.TreeStopped {
			return errors.Join(report.callerErr, process.ErrTreeNotStopped)
		}
		return report.callerErr
	}
	if report.Ready {
		return nil
	}
	err := &ExecutionPreflightError{Code: report.Code, Detail: report.Detail, TreeStopped: report.TreeStopped}
	if !report.TreeStopped {
		return errors.Join(err, process.ErrTreeNotStopped)
	}
	return err
}

// Local custom Codex aliases may reuse the official reviewed launch template.
// Unknown template options could select different approval/sandbox behavior and
// cannot be certified by a fixed-profile probe. Refuse rather than rewriting
// or silently launching a different CLI configuration.
func nativeCodexLaunchContract(def Definition, req Request) bool {
	for _, builtin := range BuiltinDefinitions() {
		if builtin.ID != "codex" {
			continue
		}
		if !slices.Equal(def.StartArgs, builtin.StartArgs) || !slices.Equal(def.DevelopmentArgs, builtin.DevelopmentArgs) ||
			!slices.Equal(def.ReviewArgs, builtin.ReviewArgs) || !slices.Equal(def.ResumeArgs, builtin.ResumeArgs) ||
			!slices.Equal(def.PromptArgs, builtin.PromptArgs) {
			return false
		}
	}
	expected := "workspace-write"
	if isReview(req) {
		expected = "read-only"
	}
	args := launchArgs(def, req)
	pair := func(key, value string) bool {
		n := 0
		for i := 0; i+1 < len(args); i++ {
			if args[i] == key && args[i+1] == value {
				n++
			}
		}
		return n == 1
	}
	return pair("--ask-for-approval", "never") && pair("--sandbox", expected) &&
		pair("--config", "windows.sandbox="+codexEffortValue(req.Executable, req.nativeSandboxMode)) &&
		pair("--config", "approval_policy="+codexEffortValue(req.Executable, "never"))
}
