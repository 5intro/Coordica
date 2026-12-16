package appserver

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var reviewFixtureOptions = ThreadOptions{Model: "fixture-model", ApprovalPolicy: "untrusted", Sandbox: "read-only", ApprovalsReviewer: "user"}

// Test-only synchronization with the synthetic peer, independent of the
// production RPC entry points blocked on a dedicated review connection.
func controlReviewFixture(t *testing.T, p *Peer, method string, params, result any) {
	t.Helper()
	if err := p.call(t.Context(), method, params, result); err != nil {
		t.Fatal(method, err)
	}
}

func TestCommandReviewRequiresDedicatedPeer(t *testing.T) {
	regular := openFixture(t, "typed-review")
	call(t, regular, "fixture/status", map[string]any{}, nil)
	if _, _, err := StartThread(t.Context(), regular, reviewFixtureOptions); !errors.Is(err, ErrUnsupported) {
		t.Fatal("pilot reused a general RPC connection", err)
	}
	p, turn := reviewFixture(t, "")
	if err := p.Call(t.Context(), "fixture/status", map[string]any{}, nil); !errors.Is(err, ErrUnsupported) {
		t.Fatal("pilot allowed a general RPC", err)
	}
	if err := turn.SteerText(t.Context(), "another input"); !errors.Is(err, ErrUnsupported) {
		t.Fatal("pilot allowed a second input", err)
	}
}

func TestCommandReviewRequiresExactNativePolicy(t *testing.T) {
	for _, scenario := range []string{"missing", "auto", "alias", "enabled-network", "missing-network"} {
		t.Run(scenario, func(t *testing.T) {
			p := openFixture(t, "typed-review-"+scenario)
			thread, _, err := StartThread(t.Context(), p, reviewFixtureOptions)
			if !errors.Is(err, ErrConfiguration) || thread.valid() {
				t.Fatalf("unexpected thread after policy mismatch: %v", err)
			}
			var status struct{ Starts, Turns int }
			controlReviewFixture(t, p, "fixture/status", map[string]any{}, &status)
			if status.Starts != 1 || status.Turns != 0 {
				t.Fatal(status)
			}
		})
	}
	p := openFixture(t, "typed-review")
	if _, _, err := ResumeThread(t.Context(), p, "native-thread", reviewFixtureOptions); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("pilot resumed an existing thread: %v", err)
	}
	standard := fixtureConfig(t, "typed-review")
	standard.Experimental = false
	peer, err := Open(t.Context(), standard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	if _, _, err := StartThread(t.Context(), peer, reviewFixtureOptions); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("pilot started without experimental negotiation: %v", err)
	}
}

func reviewFixture(t *testing.T, scenario string) (*Peer, Turn) {
	t.Helper()
	p := openFixture(t, "typed-review"+scenario)
	thread, config, err := StartThread(t.Context(), p, reviewFixtureOptions)
	if err != nil || config.ApprovalsReviewer != "user" {
		t.Fatalf("native reviewer was not verified: %v", err)
	}
	if _, err = thread.StartPlanQuestion(t.Context(), "fixture only", "high", "fixture-model"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("pilot used Plan: %v", err)
	}
	turn, err := thread.StartText(t.Context(), "fixture only", "high")
	if err != nil {
		t.Fatal(err)
	}
	if scenario == "-terminal-before-result" && nextFrame(t, p).Method != "turn/completed" {
		t.Fatal("fixture omitted the early terminal")
	}
	if nextFrame(t, p).Method != "turn/started" {
		t.Fatal("fixture omitted the native start")
	}
	return p, turn
}

func reviewPrompt(directory string) map[string]any {
	return map[string]any{"threadId": "native-thread", "turnId": "turn-1", "itemId": "one-command", "kind": "command",
		"startedAtMs": 0, "command": "pwd", "cwd": directory, "availableDecisions": []string{"accept", "decline", "cancel"},
		"commandActions": []map[string]string{{"type": "unknown", "command": "pwd"}}, "reason": nil, "environmentId": nil}
}

func TestCommandReviewRepliesOnceWithOriginalFrame(t *testing.T) {
	for _, decision := range []string{"accept", "decline"} {
		t.Run(decision, func(t *testing.T) {
			p, turn := reviewFixture(t, "")
			controlReviewFixture(t, p, "fixture/command-review", reviewPrompt(p.directory), nil)
			frame := nextFrame(t, p)
			review, err := turn.CommandReview(frame)
			if err != nil || !review.Active() || review.ItemID != "one-command" || review.Command != "pwd" ||
				review.Directory != p.directory || review.ProcessID != p.process.PID() || string(review.NativeRequestID) != `"7"` {
				t.Fatalf("unexpected native prompt: %+v %v", review, err)
			}
			if _, err := p.Respond(frame, map[string]string{"decision": decision}); !errors.Is(err, ErrStaleRequest) {
				t.Fatalf("raw response bypassed the pilot: %v", err)
			}
			for _, invalid := range []string{"acceptForSession", "cancel", "Accept", " accept "} {
				if _, err := review.Decide(invalid); !errors.Is(err, ErrInvalidAnswer) {
					t.Fatalf("unsupported decision %q: %v", invalid, err)
				}
			}
			frame.ID[1], review.NativeRequestID[1] = '8', '9'
			receipt, err := review.Decide(decision)
			if err != nil || receipt.Disposition != "queued" || string(receipt.RequestID) != `"7"` || review.Active() {
				t.Fatalf("reply failed or lost immutable id: %+v %v", receipt, err)
			}
			if _, err = review.Decide(decision); !errors.Is(err, ErrStaleRequest) {
				t.Fatalf("reply repeated: %v", err)
			}
			var status struct {
				Replies    int
				LastID     json.RawMessage
				LastResult map[string]string
			}
			controlReviewFixture(t, p, "fixture/status", map[string]any{}, &status)
			if status.Replies != 1 || string(status.LastID) != `"7"` || status.LastResult["decision"] != decision || len(p.Events()) != 0 {
				t.Fatalf("duplicate callback or incorrect wire response: %+v", status)
			}
		})
	}
}

func TestCommandReviewFencesObservedInvalidationBeforeDisplay(t *testing.T) {
	for _, operation := range []string{"fixture/resolve", "fixture/finish", "fixture/error", "fixture/file-approval", "disconnect", "early-terminal"} {
		t.Run(operation, func(t *testing.T) {
			issue := ""
			if operation == "early-terminal" {
				issue = "-terminal-before-result"
			}
			p, turn := reviewFixture(t, issue)
			controlReviewFixture(t, p, "fixture/command-review", reviewPrompt(p.directory), nil)
			frame := nextFrame(t, p)
			review, err := turn.CommandReview(frame)
			if operation != "early-terminal" && (err != nil || !review.Active()) {
				t.Fatalf("initial request missing: %v", err)
			}
			switch operation {
			case "disconnect":
				status, _ := p.Close()
				if !status.TreeStopped {
					t.Fatal("fixture tree still live")
				}
			case "early-terminal":
			case "fixture/error":
				controlReviewFixture(t, p, operation, reviewError("native-thread", "turn-1", false), nil)
			default:
				controlReviewFixture(t, p, operation, map[string]any{"requestId": "7"}, nil)
			}
			if review.Active() {
				t.Fatal("retired prompt remained active")
			}
			if _, err = turn.CommandReview(frame); !errors.Is(err, ErrStaleRequest) {
				t.Fatalf("retired request presented: %v", err)
			}
			wantClosed := operation == "fixture/resolve" || operation == "fixture/finish" || operation == "fixture/error"
			if closed := turn.CommandReviewClosed(frame); closed != wantClosed {
				t.Fatalf("attributed native closure = %t, want %t", closed, wantClosed)
			}
			if _, err = review.Decide("accept"); !errors.Is(err, ErrStaleRequest) {
				t.Fatalf("retired decision queued: %v", err)
			}
		})
	}
}

func TestCommandReviewClosedRejectsForeignAndConflictingEvidence(t *testing.T) {
	p, turn := reviewFixture(t, "")
	controlReviewFixture(t, p, "fixture/command-review", reviewPrompt(p.directory), nil)
	frame := nextFrame(t, p)
	review, err := turn.CommandReview(frame)
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []map[string]any{
		reviewError("native-thread", "turn-1", true),
		reviewError("foreign-thread", "turn-1", false),
		reviewError("native-thread", "foreign-turn", false),
	} {
		controlReviewFixture(t, p, "fixture/error", note, nil)
		if !review.Active() || turn.CommandReviewClosed(frame) {
			t.Fatal("foreign or transient error closed the command")
		}
	}
	controlReviewFixture(t, p, "fixture/resolve", map[string]any{"requestId": "7"}, nil)
	otherTurn, changed := turn, frame
	otherTurn.id = "foreign-turn"
	changed.ID = json.RawMessage(`7`)
	if !turn.CommandReviewClosed(frame) || otherTurn.CommandReviewClosed(frame) || turn.CommandReviewClosed(changed) {
		t.Fatal("closure was lost or applied to another turn or typed id")
	}
	controlReviewFixture(t, p, "fixture/file-approval", map[string]any{}, nil)
	if turn.CommandReviewClosed(frame) {
		t.Fatal("native closure masked a second approval request")
	}
}

func TestCommandReviewClosedRejectsProtocolFailure(t *testing.T) {
	p, turn := reviewFixture(t, "")
	controlReviewFixture(t, p, "fixture/command-review", reviewPrompt(p.directory), nil)
	frame := nextFrame(t, p)
	controlReviewFixture(t, p, "fixture/resolve", map[string]any{"requestId": "7"}, nil)
	if !turn.CommandReviewClosed(frame) {
		t.Fatal("exact notification did not close the callback")
	}
	_ = p.call(t.Context(), "fixture/resolve", map[string]any{"requestId": "7", "threadId": "foreign-thread"}, nil)
	if !errors.Is(p.Err(), ErrProtocol) || turn.CommandReviewClosed(frame) {
		t.Fatal("a protocol error was hidden by prior closure evidence")
	}
}

func reviewError(threadID, turnID string, retry bool) map[string]any {
	return map[string]any{"threadId": threadID, "turnId": turnID, "willRetry": retry, "error": map[string]string{"message": "fixture only"}}
}

func TestCommandReviewRejectsUnboundedOrAmbiguousCommandForms(t *testing.T) {
	for name, fields := range map[string]map[string]any{
		"stdin": {"kind": "writeStdin"}, "environment": {"environmentId": "another-environment"},
		"wrong directory": {"cwd": "/different"}, "alias": {"Kind": "command"},
		"network":   {"networkApprovalContext": map[string]string{"host": "example.invalid"}},
		"amendment": {"proposedExecpolicyAmendment": []string{"pwd"}}, "reason": {"reason": "request more access"},
		"additional permissions": {"additionalPermissions": map[string]any{}}, "subcommand": {"approvalId": "another-id"},
		"defaults": {"availableDecisions": nil}, "only decline": {"availableDecisions": []string{"decline"}},
		"session offer": {"availableDecisions": []string{"accept", "decline", "acceptForSession"}}, "hidden item": {"itemId": "item\u200b"},
		"control": {"command": "pwd\nls"}, "invisible": {"command": "pwd\u200b"}, "combined": {"command": "pwd; ls"},
		"truncated": {"command": "pwd..."}, "oversized": {"command": strings.Repeat("x", 1025)},
		"contradictory metadata": {"commandActions": []map[string]string{{"type": "unknown", "command": "ls"}}},
	} {
		t.Run(name, func(t *testing.T) {
			prompt := reviewPrompt("/fixture")
			for name, value := range fields {
				prompt[name] = value
			}
			if _, _, err := commandReviewPrompt(mustReviewJSON(t, prompt), "/fixture"); err == nil {
				t.Fatal("accepted unsupported native prompt")
			}
		})
	}
}

func mustReviewJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
