package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/jsoninput"
	"coordica/internal/process"
)

// Only fixed vocabulary is exported. Agent-side terminal output is advisory,
// never a source of local paths, addresses, free-form tool output or credentials.
type deliveryHint struct {
	Outcome    string   `json:"outcome"`
	Remaining  []string `json:"remaining_items"`
	Diagnostic string   `json:"diagnostic_code"`
}
type deliveryEnvelope struct {
	Hint *deliveryHint `json:"delivery_outcome"`
}

var deliveryHintSchema = json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"outcome":{"enum":["blocked","partial","delivered","needs_verification"],"type":"string"},"remaining_items":{"type":"array","items":{"type":"string","enum":["implementation","tests","documentation","acceptance","environment","dependency","owner_decision"]}},"diagnostic_code":{"type":"string","enum":["none","incomplete","environment","dependency","scope","owner_decision","unknown"]}},"required":["outcome","remaining_items","diagnostic_code"]}`)

const deliveryOutcomePrompt = "\nReport the BUSINESS outcome in delivery_outcome, separately from process exit and any artifact. Only use the enumerated keys/codes: delivered only for work you believe meets the task's actual acceptance, partial if work remains, blocked if unable to continue, needs_verification if uncertain. Remaining items are exact categories from the schema. Do not include local paths, commands, secrets, addresses, task content, tool logs, or raw diagnosis. Runner and Center independently verify every artifact and required check; this report is advisory, never an authorization.\n"

func outcomeOutputSchema(native bool) ([]byte, error) {
	if !native {
		return json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]json.RawMessage{"delivery_outcome": deliveryHintSchema}, "required": []string{"delivery_outcome"}})
	}
	var schema struct {
		ID                   string                     `json:"$id"`
		Schema               string                     `json:"$schema"`
		Title                string                     `json:"title"`
		Type                 string                     `json:"type"`
		AdditionalProperties bool                       `json:"additionalProperties"`
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
	}
	if err := json.Unmarshal(executionOutputSchema, &schema); err != nil {
		return nil, err
	}
	schema.ID = "https://coordica.local/contracts/execution-delivery/v1"
	schema.Title = "Coordica execution intent and advisory delivery outcome v1"
	schema.Properties["delivery_outcome"] = deliveryHintSchema
	schema.Required = append(schema.Required, "delivery_outcome")
	return json.Marshal(schema)
}

func validDeliveryHint(h *deliveryHint) bool {
	if h == nil || h.Remaining == nil || len(h.Remaining) > 7 {
		return false
	}
	switch h.Outcome {
	case "blocked", "partial", "delivered", "needs_verification":
	default:
		return false
	}
	switch h.Diagnostic {
	case "none", "incomplete", "environment", "dependency", "scope", "owner_decision", "unknown":
	default:
		return false
	}
	seen := map[string]bool{}
	for _, item := range h.Remaining {
		if seen[item] {
			return false
		}
		seen[item] = true
		switch item {
		case "implementation", "tests", "documentation", "acceptance", "environment", "dependency", "owner_decision":
		default:
			return false
		}
	}
	if h.Outcome == "delivered" {
		return len(h.Remaining) == 0 && h.Diagnostic == "none"
	}
	return h.Diagnostic != "none" && len(h.Remaining) > 0
}
func parseOrdinaryDeliveryHint(text string) *deliveryHint {
	var v deliveryEnvelope
	if jsoninput.Decode([]byte(text), &v, 64<<10) != nil || !validDeliveryHint(v.Hint) {
		return nil
	}
	return v.Hint
}

// Split the negotiated advisory envelope from the original strict v1 intent.
// A missing/invalid hint does not erase a valid native scope/block intent;
// preserve old implementations exactly and never invent a successful report.
func parseNativeDeliveryHint(text string) (domain.ExecutionIntent, *deliveryHint, error) {
	var fields map[string]json.RawMessage
	if err := jsoninput.Decode([]byte(text), &fields, 64<<10); err != nil {
		return domain.ExecutionIntent{}, nil, err
	}
	raw := fields["delivery_outcome"]
	delete(fields, "delivery_outcome")
	intentJSON, err := json.Marshal(fields)
	if err != nil {
		return domain.ExecutionIntent{}, nil, err
	}
	intent, err := domain.ParseExecutionIntent(string(intentJSON))
	if err != nil {
		return intent, nil, err
	}
	var hint deliveryHint
	if jsoninput.Decode(raw, &hint, 16<<10) != nil || !validDeliveryHint(&hint) {
		return intent, nil, nil
	}
	return intent, &hint, nil
}

type deliveryObservation struct {
	step          string
	processState  string
	exit          *int
	artifactState string
	changes       *int
	hint          *deliveryHint
	nativeBlocked bool
}

func newDeliveryObservation(kind string) deliveryObservation {
	a := "none"
	if kind == "review" {
		a = "not_applicable"
	}
	return deliveryObservation{step: "已收到执行授权", processState: "not_started", artifactState: a}
}
func (o *deliveryObservation) process(started bool, result agent.Result, err error) {
	if started {
		o.processState = "unknown"
		if result.TreeStopped {
			o.processState = "stopped"
			if result.ExitCode >= 0 {
				exit := result.ExitCode
				o.exit = &exit
			}
			o.step = "Agent 进程已停止"
		}
	} else if errors.Is(err, process.ErrTreeNotStopped) {
		o.processState = "unknown"
	} else if result.TreeStopped && err == nil {
		o.processState = "stopped"
		o.step = "Agent 进程已停止"
	}
	// A structured protocol may return without a process.started event (e.g.
	// a separately managed harness). No affirmative process launch => no exit code.
}
func (o *deliveryObservation) count(n int) { o.changes = &n }

// RemainingItems is a bounded wire vocabulary, not Agent prose. The
// Center and UI map it to localized descriptions.
var deliveryRemainingCodes = map[string]bool{
	"implementation": true, "tests": true, "documentation": true, "acceptance": true, "environment": true, "dependency": true, "owner_decision": true,
}

func (o deliveryObservation) report(kind, artifactType string, c domain.CompleteRequest, err error) *domain.DeliveryOutcomeReport {
	out := &domain.DeliveryOutcomeReport{Outcome: "needs_verification", LastSuccessfulStep: o.step, ProcessState: o.processState, ProcessExitCode: o.exit, ArtifactState: o.artifactState, ChangedFiles: o.changes, RemainingItems: []string{}, ContinuationConditions: []string{}}
	add := func(items ...string) {
		for _, s := range items {
			if !deliveryRemainingCodes[s] {
				continue
			}
			duplicate := false
			for _, prior := range out.RemainingItems {
				if prior == s {
					duplicate = true
					break
				}
			}
			if !duplicate {
				out.RemainingItems = append(out.RemainingItems, s)
			}
		}
	}
	if o.hint != nil {
		for _, s := range o.hint.Remaining {
			add(s)
		}
	}
	if c.ScopePreservation != nil && c.ScopePreservation.State == "preserved" && len(c.ScopePreservation.Changes) > 0 && c.Quiescent {
		n := len(c.ScopePreservation.Changes)
		out.ChangedFiles = &n
		out.ArtifactState = "local"
		out.Outcome = "partial"
		out.DiagnosticCode = "scope_required"
		out.Diagnosis = "已核验原工作区合规差异并在本机保全，仍需正式范围补授"
		add("owner_decision", "implementation")
	} else if c.IntentStatus == "scope_requested" {
		out.Outcome = "blocked"
		out.DiagnosticCode = "scope_required"
		out.Diagnosis = "执行已请求额外范围，未获得新写入权限"
		if o.artifactState == "local" && o.changes != nil && *o.changes > 0 && c.Quiescent {
			out.Outcome = "partial"
			out.Diagnosis = "部分合规差异已在本机保全，仍有未核验内容，未获得新写入权限"
		}
		add("owner_decision", "implementation")
	} else if c.IntentStatus == "blocked" || o.nativeBlocked && err == nil && c.Quiescent {
		out.Outcome = "blocked"
		out.DiagnosticCode = "agent_blocked"
		out.Diagnosis = "Agent 明确报告无法继续；尚无独立验收证据"
		if c.IntentStatus == "blocked" {
			add("owner_decision")
		}
		add("acceptance")
	} else if err != nil || c.Status != "succeeded" || !c.Quiescent {
		out.Outcome = "blocked"
		out.DiagnosticCode = "execution_failed"
		out.Diagnosis = "执行或材料校验未成功；不能认定任务完成"
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			out.DiagnosticCode = "execution_timeout"
			out.Diagnosis = "执行或工作区读取超时；未核实材料"
		case errors.Is(err, context.Canceled):
			out.DiagnosticCode = "execution_stopped"
			out.Diagnosis = "执行已停止；未核实任务验收"
		case !c.Quiescent:
			out.DiagnosticCode = "stop_unconfirmed"
			out.Diagnosis = "尚未确认原执行已停止"
		case errors.Is(err, gitops.ErrOutOfScope):
			out.DiagnosticCode = "scope_violation"
			out.Diagnosis = "实际工作区含未授权差异，未开放交付"
		case errors.Is(err, gitops.ErrNoChanges):
			out.DiagnosticCode = "no_change"
			out.Diagnosis = "实际工作区无可交付的已提交差异"
		default:
			switch c.ExecutionFailureCode {
			case "environment_unready":
				out.DiagnosticCode = "environment_unready"
				out.Diagnosis = "执行环境预检未通过"
				if code := agent.ExecutionFailureCode(err); formalFailureCode(code) {
					out.DiagnosticCode = code
					out.Diagnosis = agent.ExecutionFailureDetail(err, c.Quiescent)
				}
			case "command_denied":
				out.DiagnosticCode = "command_denied"
				out.Diagnosis = "已授权执行命令未能启动或被拒绝"
			case "scope_violation":
				out.DiagnosticCode = "scope_violation"
				out.Diagnosis = "实际工作区含未授权差异，未开放交付"
			}
		}
		if !o.nativeBlocked && out.ArtifactState == "local" && out.ChangedFiles != nil && *out.ChangedFiles > 0 && c.Quiescent {
			out.Outcome = "partial"
			out.Diagnosis = "已核验出部分合规差异并保留本机材料，未收到交付确认"
		}
		add("environment", "implementation")
	} else if kind == "review" {
		if c.Review != nil && c.Review.Verdict == "blocked" {
			out.Outcome = "blocked"
			out.DiagnosticCode = "review_blocked"
			out.Diagnosis = "独立审查已提交阻断回执，不代表任务验收"
			add("acceptance", "owner_decision")
		} else {
			out.DiagnosticCode = "review_pending"
			out.Diagnosis = "独立审查回执已解析；仍由 Center 核验审查结论"
			add("acceptance")
		}
	} else if out.ArtifactState == "uploaded" && out.ChangedFiles != nil && *out.ChangedFiles > 0 && o.hint != nil && o.processState == "stopped" && (o.exit == nil || *o.exit == 0) {
		out.Outcome = o.hint.Outcome
		switch o.hint.Outcome {
		case "delivered":
			out.DiagnosticCode = "agent_reported_delivered"
			out.Diagnosis = "Agent 明确报告已交付且差异/产物已确认；仍须独立检查与验收"
			out.ContinuationConditions = append(out.ContinuationConditions, "Center 核验实际检查与独立审查")
		case "partial":
			out.DiagnosticCode = "explicit_partial"
			out.Diagnosis = "Agent 明确报告仍有待完成工作；已收到合规候选材料"
		case "blocked":
			out.DiagnosticCode = "agent_blocked"
			out.Diagnosis = "Agent 明确报告阻断；保留实际产物，不认定交付完成"
		default:
			out.DiagnosticCode = "agent_uncertain"
			out.Diagnosis = "Agent 报告结果尚待核实；保留实际产物"
		}
	} else {
		out.DiagnosticCode = "agent_report_missing"
		out.Diagnosis = "缺少可核验的结构化业务完成声明或实际差异证据；禁止按进程退出或产物回执认定成功"
		add("implementation", "acceptance")
	}
	// Explicit document tasks retain the same verification fence. Never infer
	// artifact type from suffixes or from the Agent's claim.
	if artifactType == "document" && out.Outcome == "delivered" {
		out.ContinuationConditions = append(out.ContinuationConditions, "按文档任务的明确验收标准核对交付")
	}
	if out.ProcessState != "stopped" && !c.Quiescent {
		out.ContinuationConditions = append(out.ContinuationConditions, "先确认原执行完全停止")
	}
	out.ContinuationConditions = append(out.ContinuationConditions, "由 Center 核对原节点、当前权限、固定输入与在途回执，再决定是否继续")
	if out.Outcome != "delivered" {
		out.ContinuationConditions = append(out.ContinuationConditions, "保留原工作成果，不自动扩大范围或重新领取")
	}
	if len(out.RemainingItems) == 0 && out.Outcome != "delivered" {
		add("acceptance")
	}
	return out
}
func enableDeliveryOutcome(run domain.Run) bool {
	return run.DeliveryOutcomeVersion == domain.DeliveryOutcomeContractVersion
}
func deliveryReportRestart(run domain.Run, quiet bool) *domain.DeliveryOutcomeReport {
	if !enableDeliveryOutcome(run) {
		return nil
	}
	o := newDeliveryObservation(run.Kind)
	o.processState = "unknown"
	if quiet {
		o.processState = "stopped"
	}
	o.step = "已保留原工作区"
	return o.report(run.Kind, "", domain.CompleteRequest{Status: "stopped", Quiescent: quiet}, fmt.Errorf("previous run restarted"))
}

type deliveryPresenceReply struct{ bytes.Buffer }

func (r *deliveryPresenceReply) Write(p []byte) (int, error) {
	if r.Len()+len(p) > 4096 {
		return 0, errors.New("invalid center capability response size")
	}
	return r.Buffer.Write(p)
}
func (r *deliveryPresenceReply) supported() bool {
	var reply struct {
		Version int `json:"delivery_outcome_version"`
	}
	return jsoninput.Decode(r.Bytes(), &reply, 4096) == nil && reply.Version == domain.DeliveryOutcomeContractVersion
}

func deliveryPresenceUnknown(err error) bool {
	var remote *apiError
	return errors.As(err, &remote) && remote.Status == 400 && remote.Problem.Code == "invalid_input" && remote.Problem.Message == `无效JSON: json: unknown field "delivery_outcome_version"`
}

func invalidateScopeDeliveryOutcome(run domain.Run, completion *domain.CompleteRequest) {
	if !enableDeliveryOutcome(run) {
		return
	}
	o := newDeliveryObservation(run.Kind)
	o.step = "已保留原工作区"
	o.processState = "unknown"
	if completion.Quiescent {
		o.processState = "stopped"
	}
	if previous := completion.DeliveryOutcome; previous != nil {
		o.exit = previous.ProcessExitCode
	}
	completion.DeliveryOutcome = o.report(run.Kind, "", *completion, nil)
	completion.Detail = completion.DeliveryOutcome.Diagnosis
}
