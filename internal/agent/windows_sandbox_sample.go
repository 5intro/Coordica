package agent

import (
	"bytes"
	"context"
	"coordica/internal/process"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const windowsProbeScriptName = "probe.cmd"

var windowsProbeProxyKeys = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"}

// Script is fixed ASCII/CRLF. Command paths and user input are never inserted
// into it. It tests only two owned sample files within its temporary directory,
// not arbitrary project or out-of-scope files. Redirection never leaves it.
const windowsProbeScript = "@echo off\r\n" +
	"setlocal EnableExtensions DisableDelayedExpansion\r\n" +
	"type \"%~dp0input.txt\" || exit /b 7\r\n" +
	"if defined HTTP_PROXY echo COORDICA_PROXY_HTTP_PROXY\r\n" +
	"if defined HTTPS_PROXY echo COORDICA_PROXY_HTTPS_PROXY\r\n" +
	"if defined ALL_PROXY echo COORDICA_PROXY_ALL_PROXY\r\n" +
	"if defined NO_PROXY echo COORDICA_PROXY_NO_PROXY\r\n" +
	"copy /b /y \"%~dp0input.txt\" \"%~dp0output.txt\" >nul 2>nul\r\n" +
	"if errorlevel 1 (echo COORDICA_CREATE_DENIED) else (echo COORDICA_CREATE_OK)\r\n" +
	"copy /b /y \"%~dp0input.txt\" \"%~dp0existing.txt\" >nul 2>nul\r\n" +
	"if errorlevel 1 (echo COORDICA_OVERWRITE_DENIED) else (echo COORDICA_OVERWRITE_OK)\r\n" +
	"exit /b 0\r\n"

// A manual probe uses only the fixed OS curl binary and a fixed HTTPS
// destination. No URL, flag, request body or credential comes from the task.
const windowsSandboxNetworkScript = "if not exist \"%SystemRoot%\\System32\\curl.exe\" goto coordica_no_curl\r\n" +
	"\"%SystemRoot%\\System32\\curl.exe\" -q --head --fail --silent --output NUL --connect-timeout 3 --max-time 5 https://github.com/\r\n" +
	"set \"COORDICA_PROBE_EXIT=%errorlevel%\"\r\n" +
	"if \"%COORDICA_PROBE_EXIT%\"==\"0\" (echo COORDICA_NETWORK_REACHED) else if \"%COORDICA_PROBE_EXIT%\"==\"60\" (echo COORDICA_NETWORK_TLS) else if \"%COORDICA_PROBE_EXIT%\"==\"5\" (echo COORDICA_NETWORK_PROXY) else (echo COORDICA_NETWORK_UNREACHABLE)\r\n" +
	"goto coordica_end_network\r\n:coordica_no_curl\r\necho COORDICA_NETWORK_UNSUPPORTED\r\n:coordica_end_network\r\n"

type windowsSandboxSample struct {
	Dir, Marker, Original string
	NetworkProbe          bool
}

func createWindowsSandboxSample(workdir string, network ...bool) (windowsSandboxSample, error) {
	var s windowsSandboxSample
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return s, err
	}
	s.Marker = "coordica-sandbox-probe-" + hex.EncodeToString(token[:16]) + "\r\n"
	s.Original = "coordica-sandbox-original-" + hex.EncodeToString(token[16:]) + "\r\n"
	var err error
	s.Dir, err = os.MkdirTemp(workdir, "coordica-native-probe-")
	if err != nil {
		return s, err
	}
	script := windowsProbeScript
	if len(network) > 0 && network[0] {
		s.NetworkProbe = true
		script = strings.TrimSuffix(script, "exit /b 0\r\n") + windowsSandboxNetworkScript + "exit /b 0\r\n"
	}
	for name, body := range map[string]string{"input.txt": s.Marker, "existing.txt": s.Original, windowsProbeScriptName: script} {
		if err = os.WriteFile(filepath.Join(s.Dir, name), []byte(body), 0600); err != nil {
			_ = os.RemoveAll(s.Dir)
			return s, err
		}
	}
	return s, nil
}

// Inspect only the presence of named proxy variables. Never emit their values.
func configuredProxyKeys(env []string) map[string]bool {
	keys := map[string]bool{}
	for _, item := range env {
		name, value, ok := strings.Cut(item, "=")
		if !ok || value == "" {
			continue
		}
		for _, wanted := range windowsProbeProxyKeys {
			if strings.EqualFold(name, wanted) {
				keys[wanted] = true
			}
		}
	}
	return keys
}

// Only the caller context can classify cancellation as an interrupted task.
// A CollectRaw error caused by the probe's own bounded timeout is still an
// environment failure. Neither cause overrides independent tree-stop evidence.
func finishWindowsProbe(ctx context.Context, s windowsSandboxSample, profile string, wantProxy map[string]bool, out, stderr []byte, result process.Result, runErr error) ExecutionPreflight {
	stopped := !errors.Is(runErr, process.ErrTreeNotStopped) && (result.TreeStopped || result.ExitCode == -1 && runErr != nil)
	if err := ctx.Err(); err != nil {
		return canceledPreflight(err, stopped)
	}
	if !stopped {
		return preflightFailure("windows_sandbox_probe_failed", false)
	}
	return assessWindowsProbe(s, profile, wantProxy, out, stderr, result.TreeStopped && result.ExitCode == 0, runErr)
}

func assessWindowsProbe(s windowsSandboxSample, profile string, wantProxy map[string]bool, out, stderr []byte, verifiedExit bool, runErr error) ExecutionPreflight {
	diag := windowsDiagnosticCode(string(stderr))
	if diag == "windows_command_denied" {
		return preflightFailure(diag, true)
	}
	if runErr != nil || !verifiedExit {
		if errors.Is(runErr, ErrExecutionStartupEncoding) || errors.Is(runErr, process.ErrUnsafeBatchCommand) || diag == "windows_startup_encoding" {
			return preflightFailure("windows_startup_encoding", true)
		}
		if diag == "windows_network" {
			return preflightFailure("windows_network", true)
		}
		return preflightFailure("windows_sandbox_probe_failed", true)
	}
	// Parse a strict receipt: random marker, optional presence flags, then
	// fixed create/overwrite verdicts. Ignore no arbitrary text or stderr.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	networkResult := "not_tested"
	if s.NetworkProbe && len(lines) > 0 {
		code := map[string]string{"COORDICA_NETWORK_REACHED": "transport_reached", "COORDICA_NETWORK_TLS": "tls", "COORDICA_NETWORK_PROXY": "proxy", "COORDICA_NETWORK_UNREACHABLE": "network", "COORDICA_NETWORK_UNSUPPORTED": "unsupported"}[lines[len(lines)-1]]
		if code == "" {
			return preflightFailure("windows_sandbox_probe_failed", true)
		}
		networkResult = code
		lines = lines[:len(lines)-1]
	}
	if len(lines) < 3 || lines[0] != strings.TrimSpace(s.Marker) {
		return preflightFailure("windows_sandbox_read_failed", true)
	}
	observed := map[string]bool{}
	for _, line := range lines[1 : len(lines)-2] {
		key, ok := strings.CutPrefix(line, "COORDICA_PROXY_")
		valid := false
		for _, expected := range windowsProbeProxyKeys {
			valid = valid || key == expected
		}
		if !ok || !valid || observed[key] {
			return preflightFailure("windows_sandbox_read_failed", true)
		}
		observed[key] = true
	}
	if diag == "windows_startup_encoding" {
		return preflightFailure(diag, true)
	}
	output, outputErr := os.ReadFile(filepath.Join(s.Dir, "output.txt"))
	existing, existingErr := os.ReadFile(filepath.Join(s.Dir, "existing.txt"))
	input, inputErr := os.ReadFile(filepath.Join(s.Dir, "input.txt"))
	if inputErr != nil || !bytes.Equal(input, []byte(s.Marker)) {
		return preflightFailure("windows_sandbox_read_failed", true)
	}
	if profile == ":read-only" {
		if lines[len(lines)-2] != "COORDICA_CREATE_DENIED" || lines[len(lines)-1] != "COORDICA_OVERWRITE_DENIED" ||
			!os.IsNotExist(outputErr) || existingErr != nil || !bytes.Equal(existing, []byte(s.Original)) {
			return preflightFailure("windows_sandbox_readonly_violation", true)
		}
	} else if profile == ":workspace" {
		if lines[len(lines)-2] != "COORDICA_CREATE_OK" || lines[len(lines)-1] != "COORDICA_OVERWRITE_OK" ||
			outputErr != nil || existingErr != nil || !bytes.Equal(output, []byte(s.Marker)) || !bytes.Equal(existing, []byte(s.Marker)) {
			return preflightFailure("windows_sandbox_write_failed", true)
		}
	} else {
		return preflightFailure("windows_sandbox_config", true)
	}
	// Presence is not connectivity or isolation. A missing variable is a
	// diagnostic warning, not a failed local read/write permission check.
	complete := len(wantProxy) == len(observed)
	for key := range wantProxy {
		if !observed[key] {
			complete = false
		}
	}
	detail := "Windows 原生沙箱隔离读写预检通过；未检测实际网络连通性。"
	if !complete {
		detail = "Windows 原生沙箱隔离读写预检通过；部分代理变量未继承，网络尚未验证。"
	}
	networkState := networkResult
	if diag == "windows_network" {
		networkState = "reported_unavailable"
		detail += " 本次另有网络告警，不作为文件隔离失败。"
	}
	return ExecutionPreflight{Applicable: true, Ready: true, TreeStopped: true, Code: "ready", Detail: detail,
		ReadVerified: true, WriteVerified: profile == ":workspace", ReadOnlyVerified: profile == ":read-only",
		ProxyConfigured: len(wantProxy) > 0, ProxyVisible: len(observed) > 0, ProxyInheritanceComplete: complete, NetworkState: networkState}
}
