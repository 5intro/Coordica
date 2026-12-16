package appserver

import (
	"encoding/json"
	"fmt"
	"strings"
)

// This is a hand-written, schema-informed child-process fixture, not a captured
// native transcript. It validates the wire targets and counts actual operations.
type controlFixture struct {
	scenario                string
	starts, resumes, turns  int
	active                  bool
	directory, effort, text string
	fallback                bool
	callbacks               int
	replies                 []envelope
}

type controlFixtureParams struct {
	ThreadID       string `json:"threadId"`
	TurnID         string `json:"turnId"`
	ExpectedTurnID string `json:"expectedTurnId"`
	Model          string `json:"model"`
	ApprovalPolicy string `json:"approvalPolicy"`
	Reviewer       string `json:"approvalsReviewer"`
	Sandbox        string `json:"sandbox"`
	SandboxPolicy  struct {
		Type    string `json:"type"`
		Network *bool  `json:"networkAccess"`
	} `json:"sandboxPolicy"`
	Directory string                        `json:"cwd"`
	Effort    string                        `json:"effort"`
	Fallback  *bool                         `json:"allowProviderModelFallback"`
	Input     []struct{ Type, Text string } `json:"input"`
	RequestID json.RawMessage               `json:"requestId"`
}

func (f *controlFixture) openThread(method string, params controlFixtureParams, review bool, reply func(any), fail func(int)) {
	if params.Model != "fixture-model" || params.Sandbox != "read-only" || params.Directory == "" ||
		review && (method != "thread/start" || params.ApprovalPolicy != "untrusted" || params.Reviewer != "user") ||
		!review && (params.ApprovalPolicy != "on-request" || params.Reviewer != "") {
		fail(-32602)
		return
	}
	if method == "thread/start" {
		if params.Fallback == nil || *params.Fallback {
			fail(-32602)
			return
		}
		f.starts++
	} else {
		if params.ThreadID != "native-thread" {
			fail(-32001)
			return
		}
		f.resumes++
	}
	f.directory = params.Directory
	config := map[string]any{"thread": map[string]any{"id": "native-thread", "turns": []any{}},
		"model": params.Model, "modelProvider": "fixture", "cwd": params.Directory,
		"approvalPolicy": params.ApprovalPolicy, "approvalsReviewer": "user", "sandbox": map[string]string{"type": "readOnly"}}
	if review {
		config["sandbox"] = map[string]any{"type": "readOnly", "networkAccess": false}
	}
	switch f.scenario {
	case "typed-review-missing":
		delete(config, "approvalsReviewer")
	case "typed-review-auto":
		config["approvalsReviewer"] = "auto_review"
	case "typed-review-alias":
		config["approvals_reviewer"] = config["approvalsReviewer"]
		delete(config, "approvalsReviewer")
	case "typed-review-enabled-network":
		config["sandbox"] = map[string]any{"type": "readOnly", "networkAccess": true}
	case "typed-review-missing-network":
		config["sandbox"] = map[string]any{"type": "readOnly"}
	case "typed-model-mismatch":
		config["model"] = "another-model"
	case "typed-directory-mismatch":
		config["cwd"] = params.Directory + "/different"
	case "typed-missing-config":
		delete(config, "approvalPolicy")
	case "typed-null-config":
		config["approvalPolicy"] = nil
	case "typed-ambiguous-thread-key":
		config["Thread"] = config["thread"]
	case "typed-ambiguous-sandbox-key":
		config["sandbox"] = map[string]string{"type": "readOnly", "Type": "readOnly"}
	case "typed-wrong-resume-id":
		config["thread"] = map[string]any{"id": "different-thread"}
	}
	reply(config)

}

func (f *controlFixture) handle(frame envelope, reply func(any), notify func(string, any), fail func(int)) {
	var params controlFixtureParams
	if json.Unmarshal(frame.Params, &params) != nil {
		fail(-32602)
		return
	}
	id := fmt.Sprintf("turn-%d", f.turns)
	review := strings.HasPrefix(f.scenario, "typed-review")
	switch frame.Method {
	case "thread/start", "thread/resume":
		f.openThread(frame.Method, params, review, reply, fail)
	case "thread/read":
		if params.ThreadID != "native-thread" {
			fail(-32001)
			return
		}
		reply(map[string]any{"thread": map[string]any{"id": "native-thread", "turns": []any{}}})
	case "turn/start":
		if params.ThreadID != "native-thread" || f.starts+f.resumes == 0 || f.active || len(params.Input) != 1 || params.Input[0].Type != "text" {
			fail(-32001)
			return
		}
		if review && (params.ApprovalPolicy != "untrusted" || params.Reviewer != "user" || params.Directory != f.directory ||
			params.SandboxPolicy.Type != "readOnly" || params.SandboxPolicy.Network == nil || *params.SandboxPolicy.Network) {
			fail(-32602)
			return
		}
		f.turns++
		f.active, f.text, f.effort = true, params.Input[0].Text, params.Effort
		id = fmt.Sprintf("turn-%d", f.turns)
		turn := map[string]any{"id": id, "status": "inProgress", "items": []any{}}
		if f.scenario == "typed-bad-turn" {
			delete(turn, "items")
		}
		if f.scenario == "typed-review-terminal-before-result" {
			notify("turn/completed", map[string]any{"threadId": "native-thread", "turn": map[string]any{"id": id, "status": "completed"}})
		}
		reply(map[string]any{"turn": turn})
		notify("turn/started", map[string]any{"threadId": "native-thread", "turn": turn})
	case "turn/steer":
		if params.ThreadID != "native-thread" || params.ExpectedTurnID != id || !f.active || len(params.Input) != 1 {
			fail(-32001)
			return
		}
		if f.scenario == "typed-bad-steer" {
			id = "another-turn"
		}
		reply(map[string]string{"turnId": id})
	case "turn/interrupt", "fixture/finish":
		if !f.active || frame.Method == "turn/interrupt" && (params.ThreadID != "native-thread" || params.TurnID != id) {
			fail(-32001)
			return
		}
		if f.scenario == "typed-interrupt-pending" && frame.Method == "turn/interrupt" {
			reply(map[string]any{})
			return
		}
		f.active = false
		status := "completed"
		if frame.Method == "turn/interrupt" {
			status = "interrupted"
		}
		notify("turn/completed", map[string]any{"threadId": "native-thread",
			"turn": map[string]any{"id": id, "status": status, "items": []any{}}})
		reply(map[string]any{})
	case "fixture/requests", "fixture/malformed-question":
		f.callbacks++
		requestID := 6 + f.callbacks
		question := fixtureQuestion()
		question["turnId"] = id
		question["questions"] = []map[string]any{{"id": "q1", "header": "Fixture", "question": "Choose a fixture value", "isSecret": true, "isOther": true,
			"options": []map[string]string{{"label": "fixture option", "description": "fixture only"}}}}
		if f.scenario == "typed-nonblocking" {
			question["isBlocking"] = false
		}
		if frame.Method == "fixture/malformed-question" {
			question["questions"] = []map[string]string{{"id": "q1", "header": "Fixture", "question": "one"}, {"id": "q1", "header": "Fixture", "question": "two"}}
		}
		fixturePrint(map[string]any{"id": requestID, "method": "item/tool/requestUserInput", "params": question})
		fixturePrint(map[string]any{"id": fmt.Sprint(requestID), "method": "item/commandExecution/requestApproval", "params": map[string]any{
			"threadId": "native-thread", "turnId": id, "itemId": "approval-1", "startedAtMs": 0,
			"command": "fixture only", "availableDecisions": []string{"decline", "cancel"}}})
		reply(map[string]any{})
	case "fixture/file-approval", "fixture/unknown-request":
		method := "item/fileChange/requestApproval"
		if frame.Method == "fixture/unknown-request" {
			method = "item/unknown/request"
		}
		fixturePrint(map[string]any{"id": 125, "method": method, "params": map[string]any{
			"threadId": "native-thread", "turnId": id, "itemId": "file-1", "startedAtMs": 0}})
		reply(map[string]any{})
	case "fixture/command-review":
		for i := 0; i < 2; i++ {
			fixturePrint(map[string]any{"id": "7", "method": commandReviewMethod, "params": frame.Params})
		}
		reply(map[string]any{})
	case "fixture/resolve":
		requestID := params.RequestID
		if requestID == nil {
			requestID = json.RawMessage(fmt.Sprint(6 + f.callbacks))
		}
		threadID := params.ThreadID
		if threadID == "" {
			threadID = "native-thread"
		}
		notify("serverRequest/resolved", map[string]any{"threadId": threadID, "requestId": requestID})
		reply(map[string]any{})
	case "fixture/error":
		notify("error", frame.Params)
		reply(map[string]any{})
	case "fixture/pending":
		notify("fixture/pending-registered", map[string]any{})
	case "fixture/status":
		var last, lastID json.RawMessage
		if len(f.replies) > 0 {
			last = f.replies[len(f.replies)-1].Result
			lastID = f.replies[len(f.replies)-1].ID
		}
		reply(map[string]any{"starts": f.starts, "resumes": f.resumes, "turns": f.turns, "active": f.active,
			"cwd": f.directory, "effort": f.effort, "text": f.text, "fallback": f.fallback, "replies": len(f.replies), "lastResult": last, "lastID": lastID})
	default:
		fail(-32601)
	}
}
