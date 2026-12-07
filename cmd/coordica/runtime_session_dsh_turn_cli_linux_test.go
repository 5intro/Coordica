package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/runtime"
)

const dshFirstTurnWire = "initialize\nsession/new\nsession/prompt\nsession/close\n"
const dshSecondTurnWire = "initialize\nsession/resume\nsession/prompt\nsession/close\n"

func dshCLITestInput(t *testing.T, root, filename, text string) string {
	t.Helper()
	path := filepath.Join(root, filename)
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readDshCLITurns(t *testing.T, f dshCLIFixture, bindingID string) []runtime.TurnResult {
	t.Helper()
	out, stderr, err := f.call(t, "results", "")
	if err != nil {
		t.Fatalf("dsh results failed: %v %s", err, stderr)
	}
	var results struct {
		BindingID string               `json:"binding_id"`
		Turns     []runtime.TurnResult `json:"turns"`
	}
	if err := json.Unmarshal(out, &results); err != nil || results.BindingID != bindingID {
		t.Fatalf("dsh results did not return the recorded binding: %v", err)
	}
	return results.Turns
}

func assertDshCLITurn(t *testing.T, result runtime.TurnResult, receipt dshCLIReceiptFixture, ordinal int, answer string) {
	t.Helper()
	if result.BindingID != receipt.BindingID || result.RunID != receipt.RunID || result.TaskID != receipt.TaskID ||
		result.BindingGeneration != receipt.BindingGeneration || result.Ordinal != ordinal ||
		result.NativeID != (runtime.NativeSessionID{Harness: "dsh", Value: receipt.NativeSessionID}) ||
		result.NativeTurnID != "" || result.NativeRequestID != 3 || result.OpenCommandID == "" ||
		result.ReleaseCommandID != receipt.ReleaseID || result.Status != "completed" || result.Text != answer {
		t.Fatalf("mismatched terminal and release evidence for ordinal %d: %+v", ordinal, result)
	}
}

func TestRuntimeSessionDshCLITwoDurableTurns(t *testing.T) {
	f := newDshCLIFixture(t)
	firstInput := dshCLITestInput(t, f.root, "first.txt", "dsh fixture first")
	const secondText = "第二问  \n"
	secondInput := dshCLITestInput(t, f.root, "second.txt", secondText)
	first := f.successful(t, "start", "", "--title", "fixture two turn task", "--input-file", firstInput)
	original := readDshCLITurns(t, f, first.BindingID)
	f.methods(t, dshFirstTurnWire)
	if len(original) != 1 {
		t.Fatalf("first query returned %d turns", len(original))
	}
	assertDshCLITurn(t, original[0], first, 1, "fixture-answer-to-dsh fixture first")

	second := f.successful(t, "resume", "", "--release", first.ReleaseID, "--input-file", secondInput)
	if second.TaskID != first.TaskID || second.RunID != first.RunID || second.BindingID != first.BindingID ||
		second.NativeSessionID != first.NativeSessionID || second.BindingGeneration != first.BindingGeneration+1 {
		t.Fatal("resume substituted another run, binding or native session")
	}
	after := readDshCLITurns(t, f, second.BindingID)
	if len(after) != 2 || after[0] != original[0] {
		t.Fatal("reopening the ledger did not preserve the first receipt verbatim")
	}
	assertDshCLITurn(t, after[1], second, 2, "fixture-answer-to-"+secondText)
	if after[0].InputSHA256 != "" || after[1].InputSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(secondText))) {
		t.Fatal("result did not identify the exact second input bytes")
	}
	if after[0].OpenCommandID == after[1].OpenCommandID || !reflect.DeepEqual(after, reopenRuntimeSessionLedger(t, f.database).turns) {
		t.Fatal("result readback lost generation provenance or differed from the ledger")
	}
	f.failed(t, "resume", "", "--release", first.ReleaseID, "--input-file", secondInput)
	f.failed(t, "resume", "", "--release", second.ReleaseID, "--input-file", secondInput)
	f.methods(t, dshFirstTurnWire+dshSecondTurnWire)
}

func TestRuntimeSessionDshCLIExplicitResumeAloneSendsNoPrompt(t *testing.T) {
	f := newDshCLIFixture(t)
	firstInput := dshCLITestInput(t, f.root, "first.txt", "first with a release")
	secondInput := dshCLITestInput(t, f.root, "second.txt", "separate explicit prompt")
	first := f.successful(t, "start", "", "--title", "quiet resume", "--input-file", firstInput)
	original := readDshCLITurns(t, f, first.BindingID)
	quiet := f.successful(t, "resume", "", "--release", first.ReleaseID)
	f.methods(t, dshFirstTurnWire+dshCLIResumeMethods)
	if !reflect.DeepEqual(readDshCLITurns(t, f, first.BindingID), original) {
		t.Fatal("resume alone changed prior turn evidence")
	}
	second := f.successful(t, "resume", "", "--release", quiet.ReleaseID, "--input-file", secondInput)
	results := readDshCLITurns(t, f, first.BindingID)
	if len(original) != 1 || len(results) != 2 || results[0] != original[0] {
		t.Fatal("quiet resume lost the original completed turn")
	}
	assertDshCLITurn(t, results[1], second, 2, "fixture-answer-to-separate explicit prompt")
	f.methods(t, dshFirstTurnWire+dshCLIResumeMethods+dshSecondTurnWire)
}

func TestRuntimeSessionDshCLILostPromptReplyKeepsDurableUnknown(t *testing.T) {
	f := newDshCLIFixture(t)
	firstInput := dshCLITestInput(t, f.root, "first.txt", "settled first")
	secondInput := dshCLITestInput(t, f.root, "second.txt", "unsettled second")
	first := f.successful(t, "start", "", "--title", "fixture unknown second turn", "--input-file", firstInput)
	original := readDshCLITurns(t, f, first.BindingID)
	if len(original) != 1 {
		t.Fatal("missing first receipt")
	}
	if err := os.WriteFile(filepath.Join(f.config.Workspace, dshCLIMarkerFile), []byte("lost-prompt-ack"), 0600); err != nil {
		t.Fatal(err)
	}
	changedInput := dshCLITestInput(t, f.root, "changed.txt", "different second input")
	for _, input := range []string{secondInput, secondInput, changedInput} {
		stdout, stderr, err := f.call(t, "resume", "", "--release", first.ReleaseID, "--input-file", input)
		if err == nil || len(stdout) != 0 || !bytes.Contains(stderr, []byte("outcome is unknown")) || bytes.Contains(stderr, []byte("fixture-answer")) {
			t.Fatal("unknown prompt disclosed an answer, returned a receipt, or retried")
		}
	}
	after := readDshCLITurns(t, f, first.BindingID)
	if len(after) != 2 || after[0] != original[0] || after[1].Status != "unknown" ||
		after[1].InputSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("unsettled second"))) ||
		after[1].Text != "" || after[1].ReleaseCommandID != "" || after[1].BindingGeneration != first.BindingGeneration+1 {
		t.Fatal("result readback did not retain the completed and unresolved turns")
	}
	f.methods(t, dshFirstTurnWire+"initialize\nsession/resume\nsession/prompt\n")
}

func TestRuntimeSessionDshCLIInvalidOrUnauthorizedInputDoesNotStart(t *testing.T) {
	f := newDshCLIFixture(t)
	for _, value := range []string{"", "\n\t  ", "\xff", strings.Repeat("\x00", runtime.MaxTurnTextBytes)} {
		path := dshCLITestInput(t, f.root, "invalid.txt", value)
		f.failed(t, "start", "", "--title", "invalid prompt", "--input-file", path)
	}
	if _, err := os.Lstat(f.database); !os.IsNotExist(err) {
		t.Fatal("invalid input created a runtime database")
	}
	initial := f.successful(t, "start", "", "--title", "lifecycle only")
	prompt := dshCLITestInput(t, f.root, "input.txt", "unsanctioned prompt")
	f.failed(t, "resume", "", "--release", initial.ReleaseID, "--input-file", prompt)
	f.methods(t, dshCLIInitialMethods)
}
