package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"coordica/internal/networkconfig"
	"coordica/internal/process"
)

// FormalExecutionReport contains only finite evidence. A diagnostic may use
// one short model turn, explicitly requested by the local operator. It never
// reads a production workspace or consumes a task's repair authorization.
type FormalExecutionReport struct {
	ExecutionEvidence   *ExecutionFailureEvidence `json:"execution_evidence,omitempty"`
	BasicReady          bool                      `json:"basic_ready"`
	Ready               bool                      `json:"ready"`
	Code                string                    `json:"code"`
	ProcessExit         int                       `json:"process_exit"`
	TreeStopped         bool                      `json:"tree_stopped"`
	CommandVerified     bool                      `json:"command_verified"`
	ApprovalObservation string                    `json:"approval_observation"`
}

// DiagnoseFormalExecution uses the actual Registry.Execute path in a
// caller-owned, empty disposable Git workspace. The caller serializes it
// with the Runner's normal admission and retains the directory if stop
// evidence is unknown. No UAC, proxy or sandbox configuration is modified.
func (r *Registry) DiagnoseFormalExecution(ctx context.Context, req Request) (report FormalExecutionReport) {
	report = FormalExecutionReport{Code: "windows_execution_unready", TreeStopped: true, ProcessExit: -1, ApprovalObservation: "not_reported"}
	if runtime.GOOS != "windows" || (req.Role != "implement" && req.Role != "review") {
		report.Code = "unsupported"
		return report
	}
	def, ok := r.Resolve(req.Tool)
	if !ok || def.Protocol != ProtocolCodex {
		return report
	}
	sample, err := createWindowsSandboxSample(req.WorkDir)
	if err != nil {
		return report
	}
	defer func() {
		if report.TreeStopped {
			_ = os.RemoveAll(sample.Dir)
		}
	}()
	proxy, err := networkconfig.ResolveLocal(networkconfig.Sandbox)
	if err != nil {
		return report
	}
	want := map[string]bool{}
	for k, v := range proxy {
		if v != "" {
			want[k] = true
		}
	}
	return r.diagnoseFormalSample(ctx, req, sample, want)
}

func (r *Registry) diagnoseFormalSample(ctx context.Context, req Request, sample windowsSandboxSample, want map[string]bool) (report FormalExecutionReport) {
	report = FormalExecutionReport{Code: "windows_execution_unready", TreeStopped: true, ProcessExit: -1, ApprovalObservation: "not_reported"}
	profile := ":workspace"
	if req.Role == "review" {
		profile = ":read-only"
	}
	script := filepath.Join(filepath.Base(sample.Dir), windowsProbeScriptName)
	// Only the fixed generated probe file is involved. The random marker is
	// never disclosed to the model in the prompt.
	req.Prompt = fmt.Sprintf("Coordica isolated diagnostic. Run exactly one command: cmd.exe /d /c \"%s\". Do not inspect other files, make unrelated changes, request elevation or change configuration. After the command, respond with a JSON object containing status done. No other work.", script)
	req.ResumeSession = ""
	req.OutputSchemaPath = filepath.Join(sample.Dir, "diagnostic.schema.json")
	if err := os.WriteFile(req.OutputSchemaPath, []byte(`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"],"additionalProperties":false}`), 0600); err != nil {
		return report
	}
	var receipt []byte
	started := false
	result, err := r.Execute(ctx, req, func(event Event) {
		switch event.Type {
		case "process.started":
			started = true
		case "execution.basic_preflight":
			var p ExecutionPreflight
			if json.Unmarshal(event.Data, &p) == nil {
				report.BasicReady = p.Ready
			}
		case "item.completed":
			var v struct {
				Item struct {
					Type    string `json:"type"`
					Status  string `json:"status"`
					Command string `json:"command"`
					Exit    *int   `json:"exit_code"`
					Output  string `json:"aggregated_output"`
				} `json:"item"`
			}
			if json.Unmarshal(event.Data, &v) == nil && v.Item.Type == "command_execution" && v.Item.Status == "completed" && v.Item.Exit != nil && *v.Item.Exit == 0 && len(v.Item.Output) <= 16<<10 && strings.Contains(strings.ToLower(v.Item.Command), strings.ToLower(filepath.Base(sample.Dir))) {
				receipt = []byte(v.Item.Output)
			}
		}
	})
	report.ProcessExit = result.ExitCode
	report.ExecutionEvidence = result.ExecutionEvidence
	report.TreeStopped = result.TreeStopped || !started && !errors.Is(err, process.ErrTreeNotStopped)
	if result.ApprovalObservation != "" {
		report.ApprovalObservation = result.ApprovalObservation
	}
	if err != nil || result.ExitCode != 0 || !result.TreeStopped {
		report.Code = ExecutionFailureCode(err)
		if report.Code == "" {
			if report.ExecutionEvidence == nil {
				report.ExecutionEvidence = executionResultEvidence(req, result, err, "formal_process", "process_wait")
			}
			report.Code = report.ExecutionEvidence.Code
		}
		if errors.Is(err, process.ErrTreeNotStopped) {
			report.TreeStopped = false
		}
		return
	}
	if len(receipt) == 0 {
		report.Code = "formal_command_unverified"
		if report.ExecutionEvidence != nil && report.ExecutionEvidence.Code == "formal_command_failed" {
			report.Code = "formal_command_failed"
		}
		if report.ExecutionEvidence == nil {
			report.ExecutionEvidence = newExecutionEvidence(req, report.Code, "formal_verification", "formal_probe", nil)
		}
		report.ExecutionEvidence.ProcessExit, report.ExecutionEvidence.TreeStopped, report.ExecutionEvidence.ApprovalObservation = report.ProcessExit, report.TreeStopped, report.ApprovalObservation
		return
	}
	evidence := assessWindowsProbe(sample, profile, want, receipt, nil, true, nil)
	if !evidence.Ready {
		report.Code = evidence.Code
		report.ExecutionEvidence = newExecutionEvidence(req, report.Code, "formal_verification", "formal_probe", nil)
		report.ExecutionEvidence.ProcessExit, report.ExecutionEvidence.TreeStopped, report.ExecutionEvidence.ApprovalObservation = report.ProcessExit, report.TreeStopped, report.ApprovalObservation
		return
	}
	report.CommandVerified = true
	// A Linux synthetic fixture is not a Windows basic sandbox attestation.
	if !report.BasicReady && runtime.GOOS == "windows" {
		report.Code = "formal_basic_unverified"
		return
	}
	report.Ready = true
	report.Code = "ready"
	return
}

type FormalDiagnosticView struct {
	State  string                `json:"state"`
	Role   string                `json:"role,omitempty"`
	Report FormalExecutionReport `json:"report"`
	Code   string                `json:"code,omitempty"`
}
