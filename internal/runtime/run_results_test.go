package runtime

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"coordica/internal/store"
)

func runResultsRequest(binding Binding) ReadRunResultsRequest {
	return ReadRunResultsRequest{TaskID: binding.TaskID, RunID: binding.RunID, RunGeneration: binding.RunGeneration}
}

func storedRunResult(binding Binding, ordinal int, status, text string) TurnResult {
	return TurnResult{TaskID: binding.TaskID, RunID: binding.RunID, BindingID: binding.ID,
		RunGeneration: binding.RunGeneration, BindingGeneration: binding.Generation, NativeID: binding.NativeID,
		NativeTurnID: "private-native-turn-" + strconv.Itoa(ordinal), Ordinal: ordinal, Status: status, Text: text}
}

func storeRunResultTurns(t *testing.T, f ledgerFixture, turns ...TurnResult) {
	t.Helper()
	if err := f.db.Update(t.Context(), func(tx *store.Tx) error {
		for _, turn := range turns {
			if err := tx.Put(kindTurnResult, turnResultKey(turn.BindingID, turn.Ordinal), turn); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func assertRunResults(t *testing.T, f ledgerFixture, credential Credential, request ReadRunResultsRequest, turns []RunTurnResult) RunResults {
	t.Helper()
	got, err := f.ledger.ReadRunResults(t.Context(), credential, request)
	want := RunResults{TaskID: request.TaskID, RunID: request.RunID, RunGeneration: request.RunGeneration, Turns: turns}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("run results = %+v, %v; want %+v", got, err, want)
	}
	return got
}

func assertRunResultsError(t *testing.T, f ledgerFixture, credential Credential, request ReadRunResultsRequest, wantErr error) {
	t.Helper()
	got, err := f.ledger.ReadRunResults(t.Context(), credential, request)
	if !errors.Is(err, wantErr) || !reflect.DeepEqual(got, RunResults{}) {
		t.Fatalf("expected zero run results with %v, got %#v, %v", wantErr, got, err)
	}
}

func TestReadRunResultsProjectsBoundedDurableTurns(t *testing.T) {
	f, _, binding := readyTurnFixture(t, &turnFixturePort{})
	first := storedRunResult(binding, 1, "completed", "confirmed answer")
	second := storedRunResult(binding, 2, "unknown", "private-partial-answer")
	third := storedRunResult(binding, 3, "completed", "private-out-of-bounds-answer")
	storeRunResultTurns(t, f, second, third, first)
	reopenFixture(t, &f)

	request := runResultsRequest(binding)
	changes := f.db.Changes()
	got := assertRunResults(t, f, f.cred, request, []RunTurnResult{
		{Ordinal: 1, Status: "completed", Text: first.Text}, {Ordinal: 2, Status: "unknown"},
	})
	select {
	case <-changes:
		t.Fatal("reading results notified ledger change subscribers")
	default:
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{binding.ID, binding.NativeID.Value, binding.OwnerID, binding.CommandID,
		binding.Config.ProfileRef, first.NativeTurnID, second.NativeTurnID, second.Text, third.Text,
		`"binding_id"`, `"binding_generation"`, `"native_id"`, `"native_turn_id"`} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("run projection exposes private material %q", private)
		}
	}

	for _, status := range []string{"pending", "failed", "rejected", "interrupted"} {
		t.Run(status, func(t *testing.T) {
			second.Status = status
			storeRunResultTurns(t, f, second)
			assertRunResults(t, f, f.cred, request, []RunTurnResult{
				{Ordinal: 1, Status: "completed", Text: first.Text}, {Ordinal: 2, Status: status},
			})
		})
	}
}

func TestReadRunResultsRequiresCurrentReadAndExactScope(t *testing.T) {
	f, _, binding := readyTurnFixture(t, &turnFixturePort{})
	turn := storedRunResult(binding, 1, "completed", "scoped answer")
	storeRunResultTurns(t, f, turn)
	request := runResultsRequest(binding)
	want := []RunTurnResult{{Ordinal: 1, Status: "completed", Text: turn.Text}}

	setGrant := func(config GrantConfig, version int64) Credential {
		t.Helper()
		if _, err := f.manager.ConfigureGrant(t.Context(), config, version); err != nil {
			t.Fatal(err)
		}
		return Credential{PrincipalID: config.ID, Token: config.Token}
	}
	reader := GrantConfig{Grant: Grant{ID: "scoped-reader", ApplicationID: f.config.ApplicationID, Enabled: true,
		Actions: []Action{Read}, Targets: f.config.Targets}, Token: strings.Repeat("reader-token-", 4)}
	original := setGrant(reader, 0)
	assertRunResults(t, f, original, request, want)

	other := reader
	other.ID, other.ApplicationID = "other-application-reader", "application-b"
	assertRunResultsError(t, f, setGrant(other, 0), request, ErrForbidden)
	wrongTask := request
	wrongTask.TaskID = submitFixture(t, f, "other-task").Task.ID
	assertRunResultsError(t, f, original, wrongTask, ErrForbidden)

	reader.Token = strings.Repeat("rotated-reader-token-", 3)
	current := setGrant(reader, 1)
	assertRunResultsError(t, f, original, request, ErrForbidden)
	assertRunResults(t, f, current, request, want)

	reader.Actions = []Action{Register, SessionControl}
	assertRunResultsError(t, f, setGrant(reader, 2), request, ErrForbidden)
	reader.Actions = []Action{Read}
	reader.Targets = []TargetScope{{InstanceID: f.target.InstanceID, NodeID: "other-node"}}
	assertRunResultsError(t, f, setGrant(reader, 3), request, ErrForbidden)
	reader.Targets = f.config.Targets
	current = setGrant(reader, 4)
	if _, err := f.manager.ConfigureInstance(t.Context(), Instance{ID: f.target.InstanceID, ApplicationID: f.config.ApplicationID,
		NodeID: f.target.NodeID, Harness: f.target.Harness, ConfigRef: "retired-config", Support: "unsupported"}, f.target.InstanceVersion); err != nil {
		t.Fatal(err)
	}
	assertRunResults(t, f, current, request, want)
	reader.Enabled = false
	assertRunResultsError(t, f, setGrant(reader, 5), request, ErrForbidden)
}

func TestReadRunResultsHonorsHistoricalRunGeneration(t *testing.T) {
	f, producer, binding := readyTurnFixture(t, &turnFixturePort{})
	turn := storedRunResult(binding, 1, "completed", "first run answer")
	storeRunResultTurns(t, f, turn)
	request := runResultsRequest(binding)
	if _, err := producer.Release(t.Context(), f.cred, BindingRequest{Key: "release-results-run",
		BindingID: binding.ID, Generation: binding.Generation, ExpectedVersion: binding.Version}); err != nil {
		t.Fatal(err)
	}
	task := readFixture(t, f, binding.TaskID)
	if _, err := f.ledger.CancelRun(t.Context(), f.cred, CancelRequest{Key: "cancel-results-run", TaskID: task.Task.ID,
		ExpectedVersion: task.Task.Version, RunID: binding.RunID, RunGeneration: binding.RunGeneration}); err != nil {
		t.Fatal(err)
	}
	next := registerFixture(t, f, readFixture(t, f, binding.TaskID), "next-results-run").Run
	assertRunResults(t, f, f.cred, request, []RunTurnResult{{Ordinal: 1, Status: "completed", Text: turn.Text}})
	assertRunResults(t, f, f.cred,
		ReadRunResultsRequest{TaskID: next.TaskID, RunID: next.ID, RunGeneration: next.Generation}, []RunTurnResult{})

	request.RunGeneration = next.Generation
	assertRunResultsError(t, f, f.cred, request, ErrConflict)
	request.RunGeneration = 0
	assertRunResultsError(t, f, f.cred, request, ErrInvalid)
}

func TestReadRunResultsRejectsMissingAndRedirectedBindings(t *testing.T) {
	f, producer, task, run := bindingFixture(t, &countedBindingPort{})
	binding := prepareFixture(t, f, producer, task, run)
	request := runResultsRequest(binding)
	assertRunResults(t, f, f.cred, request, []RunTurnResult{})

	otherTask := submitFixture(t, f, "redirect-task")
	otherRun := registerFixture(t, f, otherTask, "redirect-run").Run
	otherBinding, err := producer.PrepareBinding(t.Context(), f.cred, PrepareBindingRequest{Key: "redirect-binding",
		TaskID: otherTask.Task.ID, RunID: otherRun.ID, RunGeneration: otherRun.Generation, ExpectedVersion: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Update(t.Context(), func(tx *store.Tx) error {
		return tx.Put(kindBindingRun, binding.RunID, otherBinding.ID)
	}); err != nil {
		t.Fatal(err)
	}
	assertRunResultsError(t, f, f.cred, request, ErrConflict)

	if err := f.db.Update(t.Context(), func(tx *store.Tx) error {
		return tx.Delete(kindBindingRun, binding.RunID)
	}); err != nil {
		t.Fatal(err)
	}
	assertRunResultsError(t, f, f.cred, request, ErrConflict)
}

func TestReadRunResultsReturnsNoPartialDataForCorruptTurns(t *testing.T) {
	f, _, binding := readyTurnFixture(t, &turnFixturePort{})
	first := storedRunResult(binding, 1, "completed", "eligible first answer")
	second := storedRunResult(binding, 2, "completed", "eligible second answer")
	storeRunResultTurns(t, f, first)
	for _, test := range []struct {
		name   string
		change func(*TurnResult)
	}{
		{"wrong binding generation", func(turn *TurnResult) { turn.BindingGeneration++ }},
		{"wrong run generation", func(turn *TurnResult) { turn.RunGeneration++ }},
		{"empty completion", func(turn *TurnResult) { turn.Text = " \t" }},
		{"oversized completion", func(turn *TurnResult) { turn.Text = strings.Repeat("x", MaxTurnTextBytes+1) }},
		{"invalid status", func(turn *TurnResult) { turn.Status = "private-unrecognized-status" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			bad := second
			test.change(&bad)
			storeRunResultTurns(t, f, bad)
			assertRunResultsError(t, f, f.cred, runResultsRequest(binding), ErrConflict)
		})
	}
}
