package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"coordica/internal/process"
)

// JSONL drivers share process supervision and framing. The terminal schemas
// remain distinct: an unfamiliar event or prose never becomes completion.
func executeJSONL(ctx context.Context, def Definition, req Request, onEvent func(Event)) (Result, error) {
	s, err := process.Start(ctx, process.Spec{Executable: req.Executable, Args: launchArgs(def, req), Dir: req.WorkDir, Env: executionEnv(req)})
	if err != nil {
		res := Result{ExitCode: -1}
		if def.Protocol == ProtocolCodex {
			res.ExecutionEvidence = executionResultEvidence(req, res, err, "cli_launch", "process_start")
		}
		return res, err
	}
	emit(onEvent, "process.started", map[string]int{"pid": s.PID()})
	inputDone := make(chan error, 1)
	// A synchronous start receipt can revoke this launch. Never begin
	// sending input after that rejection. Still drain and wait for stop proof.
	go func() { inputDone <- errors.Join(writeJSONLPrompt(ctx, req.Prompt, s.Write), s.CloseInput()) }()
	result := Result{ExitCode: -1}
	complete := false
	var protocolErr error
	var commandDiagnostic, transientDiagnostic, stderrDiagnostic error
	var formalEvidence, lastCommand, structuredHelper *ExecutionFailureEvidence
	var approvalObservation, helperHint string
	for output := range s.Output() {
		if output.Stream != "stdout" {
			if def.Protocol == ProtocolCodex {
				diagnostic := executionDiagnostic(windowsDiagnosticCode(string(output.Line)))
				// Plain stderr has no authoritative tool status. It can refine
				// an already failed protocol/process, not manufacture failure.
				stderrDiagnostic = mergeExecutionDiagnostic(stderrDiagnostic, diagnostic)
				if hint := codexHelperFailure(string(output.Line)); hint != "" {
					if helperHint == "" {
						helperHint = hint
					}
				}
			}
			continue
		}
		if strings.TrimSpace(string(output.Line)) == "" {
			continue
		}
		var envelope struct {
			Type             string          `json:"type"`
			ThreadID         string          `json:"thread_id"`
			SessionID        string          `json:"session_id"`
			Subtype          string          `json:"subtype"`
			IsError          bool            `json:"is_error"`
			Result           string          `json:"result"`
			Message          string          `json:"message"`
			StructuredOutput json.RawMessage `json:"structured_output"`
			Error            json.RawMessage `json:"error"`
			Payload          json.RawMessage `json:"payload"`
			ApprovalPolicy   json.RawMessage `json:"approval_policy"`
			Item             struct {
				Type             string `json:"type"`
				Text             string `json:"text"`
				Message          string `json:"message"`
				Status           string `json:"status"`
				ExitCode         *int   `json:"exit_code"`
				AggregatedOutput string `json:"aggregated_output"`
			} `json:"item"`
		}
		if json.Unmarshal(output.Line, &envelope) != nil || envelope.Type == "" {
			protocolErr = ErrProtocol
			s.Stop()
			continue
		}
		onEvent(Event{Type: envelope.Type, Data: sanitize(output.Line)})
		switch def.Protocol {
		case ProtocolCodex:
			switch envelope.Type {
			case "thread.started":
				result.SessionID = envelope.ThreadID
			case "turn_context", "turn.context":
				// Only a structured runtime observation can attest the policy.
				// Do not infer it from CLI arguments or an Agent's text.
				observed := codexApprovalObservation(envelope.ApprovalPolicy, envelope.Payload)
				if observed == "mismatch" {
					approvalObservation = observed
					formalEvidence = preferExecutionEvidence(formalEvidence, newExecutionEvidence(req, "windows_approval_policy_mismatch", "approval_policy", "turn_context", nil))
					s.Stop()
				} else if approvalObservation != "mismatch" && observed != "" {
					approvalObservation = observed
				}
			case "item.completed":
				if envelope.Item.Type == "agent_message" {
					result.OutputText = envelope.Item.Text
				} else if envelope.Item.Type == "command_execution" && envelope.Item.ExitCode != nil {
					// Negative internal status is distinct from ordinary command
					// failures. Only a later successful command clears it.
					if *envelope.Item.ExitCode < 0 && (envelope.Item.Status == "failed" || envelope.Item.Status == "completed") {
						code := codexFormalCommandFailure(envelope.Item.AggregatedOutput)
						if code == "windows_command_not_started" && helperHint != "" {
							code = helperHint
						}
						lastCommand = newExecutionEvidence(req, code, "formal_command", "command_event", envelope.Item.ExitCode)
						formalEvidence = preferExecutionEvidence(formalEvidence, lastCommand)
					} else if *envelope.Item.ExitCode == 0 && envelope.Item.Status == "completed" {
						// A genuine completed command proves recovery from prior
						// helper failures. A policy mismatch is sticky.
						if approvalObservation != "mismatch" {
							formalEvidence = nil
						}
						structuredHelper = nil
						helperHint = ""
						lastCommand = nil
						result.CommandSucceeded = true
					} else if *envelope.Item.ExitCode > 0 && (envelope.Item.Status == "failed" || envelope.Item.Status == "completed") {
						lastCommand = newExecutionEvidence(req, "formal_command_failed", "formal_command", "command_event", envelope.Item.ExitCode)
					}
				} else if envelope.Item.Type == "error" {
					if hint := codexHelperFailure(envelope.Item.Message); hint != "" {
						structuredHelper = preferExecutionEvidence(structuredHelper, newExecutionEvidence(req, hint, "formal_command", "tool_error", nil))
					}
					commandDiagnostic, transientDiagnostic = classifyCodexError(envelope.Item.Message, commandDiagnostic, transientDiagnostic)
				}
				// command_execution.aggregated_output is application-controlled
				// even when its command failed. An agent may fix a failed test,
				// encoding error, or connection problem and finish normally.
			case "error":
				if hint := codexHelperFailure(envelope.Message); hint != "" {
					structuredHelper = preferExecutionEvidence(structuredHelper, newExecutionEvidence(req, hint, "formal_command", "tool_error", nil))
				}
				commandDiagnostic, transientDiagnostic = classifyCodexError(envelope.Message, commandDiagnostic, transientDiagnostic)
			case "turn.completed":
				complete = true
			case "turn.failed":
				protocolErr = errors.New("JSONL turn failed")
				complete = false
				var terminal struct {
					Message string `json:"message"`
				}
				if json.Unmarshal(envelope.Error, &terminal) == nil {
					// The protocol itself reports this terminal error, rather
					// than a command printing application-controlled text.
					if hint := codexHelperFailure(terminal.Message); hint != "" {
						formalEvidence = preferExecutionEvidence(formalEvidence, newExecutionEvidence(req, hint, "formal_command", "tool_error", nil))
					}
					diagnostic := executionDiagnostic(windowsDiagnosticCode(terminal.Message))
					commandDiagnostic = mergeExecutionDiagnostic(commandDiagnostic, diagnostic)
				}
				// Reconnection diagnostics are not terminal outcomes.
			}
		case ProtocolClaude:
			if envelope.SessionID != "" {
				result.SessionID = envelope.SessionID
			}
			if envelope.Type == "result" {
				if envelope.IsError || envelope.Subtype != "success" {
					protocolErr = errors.New("stream result failed or unknown")
				} else {
					if req.OutputSchemaPath != "" {
						structured := bytes.TrimSpace(envelope.StructuredOutput)
						if len(structured) == 0 || structured[0] != '{' {
							protocolErr = errors.New("Claude result omitted structured_output object")
							complete = false
						} else {
							complete = true
							result.OutputText = string(structured)
						}
					} else {
						complete = true
						result.OutputText = envelope.Result
					}
				}
			}
		}
		if len(result.OutputText) > 8<<20 {
			protocolErr = errors.New("agent result exceeds size limit")
			s.Stop()
		}
	}
	status, waitErr := s.Wait()
	result.ExitCode, result.TreeStopped = status.ExitCode, status.TreeStopped
	if !complete || result.SessionID == "" {
		protocolErr = errors.Join(protocolErr, ErrProtocol)
	}
	inputErr := <-inputDone
	if def.Protocol == ProtocolCodex {
		if formalEvidence != nil && formalEvidence.Code == "windows_command_not_started" && helperHint != "" {
			// A stderr hint may refine an independently observed negative
			// inner command, but stderr alone never establishes failure.
			formalEvidence.Code = helperHint
		}
		formalEvidence = preferExecutionEvidence(formalEvidence, structuredHelper)
		if approvalObservation == "mismatch" {
			formalEvidence = preferExecutionEvidence(formalEvidence, newExecutionEvidence(req, "windows_approval_policy_mismatch", "approval_policy", "turn_context", nil))
		}
		if code := ExecutionFailureCode(commandDiagnostic); code != "" {
			formalEvidence = preferExecutionEvidence(formalEvidence, newExecutionEvidence(req, code, "formal_command", "tool_error", nil))
		}
		result.ApprovalObservation = approvalObservation
		if formalEvidence != nil && ctx.Err() == nil && ExecutionFailureCode(commandDiagnostic) != formalEvidence.Code {
			commandDiagnostic = preflightFailure(formalEvidence.Code, result.TreeStopped).executionError()
		}
	}
	if waitErr != nil || protocolErr != nil || inputErr != nil || result.ExitCode != 0 {
		// A transient structured host error may explain an independently
		// failed process/turn, but not a completed successful recovery.
		// An authoritative terminal error wins over plain stderr.
		if commandDiagnostic == nil {
			commandDiagnostic = transientDiagnostic
		}
		if commandDiagnostic == nil {
			commandDiagnostic = stderrDiagnostic
		}
	}
	// A recovered reconnection notice is not failure, but confirmed tool
	// denial cannot become an ordinary business no-op or successful Run.
	combined := errors.Join(waitErr, protocolErr, commandDiagnostic, inputErr)
	if def.Protocol == ProtocolCodex {
		ev := formalEvidence
		if ev == nil && combined != nil {
			// Do not classify ordinary positive command exits as a host
			// failure; process/turn errors keep distinct bounded evidence.
			ev = executionResultEvidence(req, result, combined, "formal_process", "process_wait")
			if ev.Code == "formal_execution_failed" && result.ExitCode != 0 {
				ev.Code = "formal_process_nonzero"
			}
			if lastCommand != nil {
				ev.InternalExit = lastCommand.InternalExit
			}
		} else if ev == nil && lastCommand != nil {
			ev = lastCommand
		}
		if ev != nil {
			ev.ProcessExit, ev.TreeStopped, ev.ApprovalObservation = result.ExitCode, result.TreeStopped, result.ApprovalObservation
		}
		result.ExecutionEvidence = ev
	}
	return result, combined
}

// Host/approval classification requires the Codex protocol's error envelope,
// not stdout/stderr embedded inside a workspace command item.
func classifyCodexError(message string, terminal, transient error) (error, error) {
	diagnostic := executionDiagnostic(windowsDiagnosticCode(message))
	if errors.Is(diagnostic, ErrExecutionCommandDenied) || errors.Is(diagnostic, ErrExecutionStartupEncoding) {
		return mergeExecutionDiagnostic(terminal, diagnostic), transient
	}
	return terminal, mergeExecutionDiagnostic(transient, diagnostic)
}

func writeJSONLPrompt(ctx context.Context, prompt string, write func([]byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return write([]byte(prompt))
}

// Claude accepts an inline schema argument. The trusted caller supplies a file
// like Codex, but file I/O and protocol translation stay inside this adapter.
func readClaudeSchema(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil {
		return "", err
	}
	if len(b) > 64<<10 {
		return "", errors.New("bounded JSON object output schema required")
	}
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '{' || !json.Valid(b) {
		return "", errors.New("bounded JSON object output schema required")
	}
	return string(b), nil
}
