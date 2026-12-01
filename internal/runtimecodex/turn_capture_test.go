package runtimecodex

import (
	"testing"

	"coordica/internal/runtime"
)

func TestTurnCaptureFencesOldAndForeignEvidenceAcrossReplies(t *testing.T) {
	var capture turnCapture
	first, err := capture.begin("owned-thread")
	if err != nil {
		t.Fatal(err)
	}
	capture.observe(turnSignal{method: "item/completed", threadID: "owned-thread", turnID: "turn-1", itemID: "message", text: "first answer"})
	capture.observe(turnSignal{method: "turn/completed", threadID: "owned-thread", turnID: "turn-1", status: "completed"})
	if !capture.bind(first, "turn-1", "inProgress") || first.result != (runtime.TerminalTurn{NativeTurnID: "turn-1", Status: "completed", Text: "first answer"}) {
		t.Fatalf("early answer was lost: %+v", first.result)
	}
	capture.retire(first, false)

	second, err := capture.begin("owned-thread")
	if err != nil {
		t.Fatal(err)
	}
	capture.observe(turnSignal{method: "item/completed", threadID: "owned-thread", turnID: "turn-1", itemID: "message", text: "late"})
	capture.observe(turnSignal{method: "turn/completed", threadID: "foreign-thread", turnID: "turn-2", status: "failed"})
	if !capture.canReject(second) || !capture.bind(second, "turn-2", "inProgress") || second.result.Status != "" {
		t.Fatalf("old or foreign evidence crossed the reply fence: %+v", second.result)
	}
	capture.observe(turnSignal{method: "item/completed", threadID: "owned-thread", turnID: "turn-2", itemID: "message", text: "second answer"})
	capture.observe(turnSignal{method: "turn/completed", threadID: "owned-thread", turnID: "turn-2", status: "completed"})
	if second.result != (runtime.TerminalTurn{NativeTurnID: "turn-2", Status: "completed", Text: "second answer"}) {
		t.Fatalf("second answer was lost: %+v", second.result)
	}
	capture.retire(second, false)
	third, err := capture.begin("owned-thread")
	if err != nil || capture.bind(third, "turn-1", "inProgress") {
		t.Fatalf("reused native turn ID was accepted: %v", err)
	}
}

func TestTurnCaptureDoesNotAcceptRejectionOrCompletionAfterContradictingEvidence(t *testing.T) {
	var capture turnCapture
	attempt, err := capture.begin("thread")
	if err != nil {
		t.Fatal(err)
	}
	capture.observe(turnSignal{method: "turn/started", threadID: "thread", turnID: "turn"})
	if capture.canReject(attempt) {
		t.Fatal("native side effect was ignored beside an explicit RPC rejection")
	}
	capture.observe(turnSignal{method: "item/completed", threadID: "thread", turnID: "turn", itemID: "message", text: "answer"})
	capture.observe(turnSignal{method: "turn/completed", threadID: "thread", turnID: "turn", status: "completed"})
	capture.observe(turnSignal{method: "error", threadID: "thread", turnID: "turn"})
	if !capture.bind(attempt, "turn", "inProgress") || attempt.result != unknownTurn("turn") {
		t.Fatalf("contradictory terminal was accepted: %+v", attempt.result)
	}
}
