package runtimecodex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

const (
	reviewFixtureEnv = "COORDICA_TEST_COMMAND_REVIEW"
	resolveGate      = "resolve-original-request"
	reviewTrace      = "review-wire.log"
	reviewThread     = "fixture-thread"
	reviewTurn       = "fixture-turn"
	reviewCommand    = "pwd" // Wire data only. The peer never executes a command.
	reviewStart      = "initialize\ninitialized\nthread/start\n"
)

// The test executable is the only app-server launched by this fixture.
func TestMain(m *testing.M) {
	scenario := os.Getenv(reviewFixtureEnv)
	if scenario == "" {
		os.Exit(m.Run())
	}
	if len(os.Args) != 2 || os.Args[1] != "app-server" {
		os.Exit(2)
	}
	runReviewPeer(scenario)
	os.Exit(0)
}

type reviewPacket map[string]any

type reviewFrame struct {
	ID     json.RawMessage
	Method string
	Params struct {
		CWD, Model, ApprovalPolicy, ApprovalsReviewer, Sandbox, ThreadID string
		AllowProviderModelFallback                                       *bool
		Capabilities                                                     struct{ ExperimentalAPI bool }
		SandboxPolicy                                                    struct {
			Type          string
			NetworkAccess *bool
		}
	}
	Result json.RawMessage
}

func runReviewPeer(scenario string) {
	log, err := os.OpenFile(reviewTrace, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		panic(err)
	}
	defer log.Close()
	encoder := json.NewEncoder(os.Stdout)
	send := func(packet reviewPacket) {
		if err := encoder.Encode(packet); err != nil {
			panic(err)
		}
	}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var frame reviewFrame
		if err := json.Unmarshal(scan.Bytes(), &frame); err != nil {
			panic(err)
		}
		params := frame.Params
		if frame.Method == "turn/start" {
			fmt.Fprintln(log, frame.Method, os.Getpid())
		} else if frame.Method != "" {
			fmt.Fprintln(log, frame.Method)
		}
		reply := func(result reviewPacket) { send(reviewPacket{"id": frame.ID, "result": result}) }
		switch frame.Method {
		case "initialize":
			if !params.Capabilities.ExperimentalAPI {
				panic("experimental capability missing")
			}
			reply(reviewPacket{"userAgent": "fixture"})
		case "initialized":
		case "thread/start":
			if params.ApprovalPolicy != "untrusted" || params.ApprovalsReviewer != "user" || params.Sandbox != "read-only" ||
				params.AllowProviderModelFallback == nil || *params.AllowProviderModelFallback || params.Model != "fixture-model" {
				panic("wrong thread policy")
			}
			result := reviewPacket{"thread": reviewPacket{"id": reviewThread}, "model": params.Model, "modelProvider": "fixture", "cwd": params.CWD,
				"approvalPolicy": "untrusted", "sandbox": reviewPacket{"type": "readOnly", "networkAccess": false}}
			if scenario != "missing" {
				result["approvalsReviewer"] = scenario
			}
			reply(result)
		case "turn/start":
			frame.requestReview(send, reply)
		case "":
			fmt.Fprintf(log, "reply %s %s\n", frame.ID, frame.Result)
			send(reviewPacket{"method": "serverRequest/resolved", "params": reviewPacket{"threadId": reviewThread, "requestId": frame.ID}})
			if os.Getenv("REVIEW_LOSE_TERMINAL") == "1" {
				return
			}
			send(reviewPacket{"method": "item/completed", "params": reviewPacket{
				"threadId": reviewThread, "turnId": reviewTurn,
				"item": reviewPacket{"id": "final", "type": "agentMessage", "phase": "final_answer", "text": "fixture reply"}}})
			send(reviewPacket{"method": "turn/completed", "params": reviewPacket{
				"threadId": reviewThread, "turn": reviewPacket{"id": reviewTurn, "status": "completed", "items": []any{}, "error": nil}}})
		default:
			panic("unexpected app-server method")
		}
	}
}

func (frame reviewFrame) requestReview(send, reply func(reviewPacket)) {
	params := frame.Params
	if params.ThreadID != reviewThread || params.ApprovalPolicy != "untrusted" || params.ApprovalsReviewer != "user" ||
		params.SandboxPolicy.Type != "readOnly" || params.SandboxPolicy.NetworkAccess == nil || *params.SandboxPolicy.NetworkAccess {
		panic("wrong turn policy")
	}
	start := func() {
		reply(reviewPacket{"turn": reviewPacket{"id": reviewTurn, "status": "inProgress", "items": []any{}}})
	}
	var id any = 7
	interrupted := os.Getenv("REVIEW_EARLY_INTERRUPTION") == "1"
	if interrupted || os.Getenv("REVIEW_STRING_ID") == "1" {
		id = "7"
	} else {
		start()
	}
	send(reviewPacket{"id": id, "method": "item/commandExecution/requestApproval", "params": reviewPacket{
		"threadId": reviewThread, "turnId": reviewTurn, "itemId": "fixture-item", "kind": "command", "startedAtMs": 1760000000000,
		"command": reviewCommand, "cwd": params.CWD, "availableDecisions": []string{"accept", "decline"}}})
	if interrupted {
		// The request is already resolved when turn/start reveals its ID.
		send(reviewPacket{"method": "serverRequest/resolved", "params": reviewPacket{"threadId": reviewThread, "requestId": id}})
		start()
		waitReviewGate()
		send(reviewPacket{"method": "turn/completed", "params": reviewPacket{"threadId": reviewThread,
			"turn": reviewPacket{"id": reviewTurn, "status": "interrupted", "items": []any{}, "error": nil}}})
		return
	}
	// Exercise an early callback before the turn/start response.
	if id == "7" {
		start()
	}

	if os.Getenv("REVIEW_RESOLVE_FIRST") == "1" {
		// The parent opens this gate only after the pending review is visible.
		waitReviewGate()
		send(reviewPacket{"method": "serverRequest/resolved", "params": reviewPacket{"threadId": reviewThread, "requestId": id}})
	}
}

func waitReviewGate() {
	deadline := time.Now().Add(15 * time.Second)
	for {
		if time.Now().After(deadline) {
			panic("parent did not open the review gate")
		}
		_, err := os.Stat(resolveGate)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			panic(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
