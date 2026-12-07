package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/store"
)

type countedResumePort struct {
	turnFixturePort
	resumes atomic.Int32
	resume  func(context.Context, NativeCreate, NativeSessionID) (NativeCreation, error)
}

func newCountedResumePort(closeAcknowledged bool) *countedResumePort {
	port := &countedResumePort{}
	port.stop = func(_ context.Context, call NativeCreate, id NativeSessionID) (BindingStop, error) {
		return BindingStop{BindingID: call.BindingID, OwnerID: call.OwnerID, NativeID: id, TreeStopped: true, SessionClosed: closeAcknowledged}, nil
	}
	port.run = func(context.Context, Binding, string) (TerminalTurn, error) {
		return TerminalTurn{NativeTurnID: "explicit-native-turn", Status: "completed", Text: "explicit turn result"}, nil
	}
	return port
}

func (p *countedResumePort) Resume(ctx context.Context, call NativeCreate, id NativeSessionID) (NativeCreation, error) {
	p.resumes.Add(1)
	if p.resume != nil {
		return p.resume(ctx, call, id)
	}
	return NativeCreation{Outcome: "confirmed", ID: id, Effective: call.Config}, nil
}

func newResumeProducer(t *testing.T, db *store.Store, config BindingConfig, port BindingPort) *BindingProducer {
	t.Helper()
	p, err := NewBindingProducer(db, config, port)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func releasedDshBinding(t *testing.T, port *countedResumePort) (ledgerFixture, *BindingProducer, Binding) {
	t.Helper()
	f := fixtureLedger(t)
	f.target.InstanceID, f.target.Harness = "instance-dsh", "dsh"
	f.config.Actions = append(f.config.Actions, SessionControl, StartTurn)
	f.config.Targets = append(f.config.Targets, TargetScope{InstanceID: f.target.InstanceID, NodeID: f.target.NodeID})
	if _, err := f.manager.ConfigureGrant(t.Context(), f.config, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.ConfigureInstance(t.Context(), Instance{ID: f.target.InstanceID, ApplicationID: f.config.ApplicationID,
		NodeID: f.target.NodeID, Harness: "dsh", ConfigRef: "fixture-config-v1", Support: "unknown", Enabled: true}, 0); err != nil {
		t.Fatal(err)
	}
	config := BindingConfig{Target: f.target, InstanceConfigRef: "fixture-config-v1", ProfileRef: "fixture-acp-profile",
		WorkspaceFingerprint: "fixture-workspace", ProtocolVersion: "acp-v1", ApprovalPolicy: "on-request", Sandbox: "read-only",
		ResumeScope: BindingResumeScope{StorageID: "fixture-jsonl-root", AuthorityID: "fixture-auth-domain"}}
	owner := newResumeProducer(t, f.db, config, port)
	task := submitFixture(t, f, "resume-task")
	run := registerFixture(t, f, task, "resume-run")
	prepared := prepareFixture(t, f, owner, task, run)
	ready, err := owner.Produce(t.Context(), f.cred, prepared.ID)
	if err != nil || ready.State != "ready" || ready.NativeID.Value == "" {
		t.Fatalf("seed dsh binding: %+v %v", ready, err)
	}
	stopped, err := owner.Release(t.Context(), f.cred, resumeFixtureRequest(ready, "first-release"))
	if err != nil || stopped.State != "released" || !stopped.CleanupStopped || stopped.NativeID != ready.NativeID {
		t.Fatalf("seed release: %+v %v", stopped, err)
	}
	persisted, command := readBindingHost(t, f, stopped.ID)
	if persisted != stopped || command.Stop.NativeID != stopped.NativeID || !command.Stop.TreeStopped {
		t.Fatalf("release did not persist matching stop evidence: %+v %+v", persisted, command.Stop)
	}
	return f, owner, stopped
}

func resumeFixtureRequest(b Binding, key string) BindingRequest {
	return BindingRequest{Key: key, BindingID: b.ID, ExpectedVersion: b.Version, Generation: b.Generation}
}

func assertResumePortCalls(t *testing.T, port *countedResumePort, resumes int32) {
	t.Helper()
	if port.resumes.Load() != resumes || port.creates.Load() != 0 || port.turns.Load() != 0 {
		t.Fatalf("native call counts: resume=%d create=%d prompt=%d, expected resume=%d only",
			port.resumes.Load(), port.creates.Load(), port.turns.Load(), resumes)
	}
}

func assertResumeIdentity(t *testing.T, before, after Binding) {
	t.Helper()
	if after.ID != before.ID || after.ApplicationID != before.ApplicationID || after.TaskID != before.TaskID ||
		after.RunID != before.RunID || after.RunGeneration != before.RunGeneration || after.ContextID != before.ContextID ||
		after.ContextVersion != before.ContextVersion || after.AuthorizationVersion != before.AuthorizationVersion ||
		after.PrincipalID != before.PrincipalID || after.Config != before.Config || after.NativeID != before.NativeID {
		t.Fatalf("resume changed durable identity: before=%+v after=%+v", before, after)
	}
}

func TestBindingResumeReopensSQLiteWithExactIdentity(t *testing.T) {
	originalPort := newCountedResumePort(true)
	f, originalOwner, stopped := releasedDshBinding(t, originalPort)
	if got, err := originalOwner.Resume(t.Context(), f.cred, resumeFixtureRequest(stopped, "same-owner")); !errors.Is(err, ErrConflict) || got.State == "ready" {
		t.Fatalf("released producer acquired a new generation for its old owner: %+v %v", got, err)
	}
	if got, _ := readBindingHost(t, f, stopped.ID); got != stopped || originalPort.resumes.Load() != 0 ||
		originalPort.creates.Load() != 1 || originalPort.stops.Load() != 1 || originalPort.turns.Load() != 0 {
		t.Fatal("rejected old owner altered the release or reached the native port")
	}
	taskBefore := readFixture(t, f, stopped.TaskID)
	reopenFixture(t, &f)
	port := newCountedResumePort(true)
	producer := newResumeProducer(t, f.db, stopped.Config, port)
	assertResumePortCalls(t, port, 0)
	var claimed Binding
	var nativeCall NativeCreate
	var nativeID NativeSessionID
	port.resume = func(ctx context.Context, call NativeCreate, id NativeSessionID) (NativeCreation, error) {
		var err error
		claimed, err = f.ledger.ReadBinding(ctx, f.cred, stopped.ID)
		nativeCall, nativeID = call, id
		return NativeCreation{Outcome: "confirmed", ID: id, Effective: call.Config}, err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := resumeFixtureRequest(stopped, "resume-after-reopen")
	ready, err := producer.Resume(ctx, f.cred, request)
	if err != nil || ready.State != "ready" || ready.Outcome != "confirmed" || ready.CleanupStopped {
		t.Fatalf("confirmed resume did not establish a live binding: %+v %v", ready, err)
	}
	assertResumeIdentity(t, stopped, ready)
	if claimed.State != "resuming" || claimed.Generation != stopped.Generation+1 ||
		claimed.Version <= stopped.Version || claimed.OwnerID != producer.owner || claimed.OwnerID == stopped.OwnerID ||
		claimed.CommandID == stopped.CommandID || ready.OwnerID != claimed.OwnerID ||
		ready.Generation != claimed.Generation || ready.Version <= claimed.Version {
		t.Fatalf("resume I/O did not follow a durable new owner/generation claim: claim=%+v ready=%+v", claimed, ready)
	}
	if nativeID != stopped.NativeID || nativeCall != (NativeCreate{BindingID: stopped.ID, CommandID: claimed.CommandID,
		OwnerID: claimed.OwnerID, Generation: claimed.Generation, TaskID: stopped.TaskID, RunID: stopped.RunID,
		RunGeneration: stopped.RunGeneration, Config: stopped.Config}) {
		t.Fatalf("port did not receive the same native session and the exact claim: %+v %+v", nativeCall, nativeID)
	}
	assertResumePortCalls(t, port, 1)
	if port.stops.Load() != 0 {
		t.Fatal("successful resume stopped the new owner")
	}
	if originalPort.creates.Load() != 1 || originalPort.stops.Load() != 1 || originalPort.resumes.Load() != 0 {
		t.Fatal("resume used the original producer or created another session")
	}
	reopenFixture(t, &f)
	persisted, command := readBindingHost(t, f, stopped.ID)
	if persisted != ready || command.Operation != "resume" || command.State != "completed" {
		t.Fatalf("reopen lost the exact successful resume: %+v %+v", persisted, command)
	}
	reopened := newResumeProducer(t, f.db, stopped.Config, port)
	if got, err := reopened.Resume(t.Context(), f.cred, request); !errors.Is(err, ErrConflict) || got.State == "ready" {
		t.Fatalf("original resume receipt was treated as new-owner liveness: %+v %v", got, err)
	}
	assertResumePortCalls(t, port, 1)
	persisted, _ = readBindingHost(t, f, stopped.ID)
	taskAfter := readFixture(t, f, stopped.TaskID)
	if persisted != ready || taskAfter.Task.CurrentRunID != stopped.RunID || taskAfter.Task.State != "open" ||
		taskAfter.Context != taskBefore.Context {
		t.Fatal("reopening or reissuing resume changed the ready binding, task, or context")
	}
}

func TestBindingResumeConcurrentClaimsAndLateAckAreFenced(t *testing.T) {
	f, _, stopped := releasedDshBinding(t, newCountedResumePort(true))
	port := newCountedResumePort(true)
	owner := newResumeProducer(t, f.db, stopped.Config, port)
	otherDB, err := store.Open(f.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = otherDB.Close() })
	other := newResumeProducer(t, otherDB, stopped.Config, port)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered, acknowledge := make(chan struct{}, 1), make(chan struct{})
	port.resume = func(ctx context.Context, call NativeCreate, id NativeSessionID) (NativeCreation, error) {
		if call.OwnerID == owner.owner {
			entered <- struct{}{}
			select {
			case <-acknowledge:
			case <-ctx.Done():
				return NativeCreation{Outcome: "unknown"}, ctx.Err()
			}
		}
		return NativeCreation{Outcome: "confirmed", ID: id, Effective: call.Config}, nil
	}
	type resumeResult struct {
		binding Binding
		err     error
	}
	done := make(chan resumeResult, 1)
	request := resumeFixtureRequest(stopped, "claim-resume")
	go func() {
		got, err := owner.Resume(ctx, f.cred, request)
		done <- resumeResult{got, err}
	}()
	select {
	case <-entered:
	case result := <-done:
		t.Fatalf("owner finished before reaching resume port: %v", result.err)
	case <-ctx.Done():
		t.Fatal("resume did not reach port")
	}
	claimed, err := New(otherDB).ReadBinding(ctx, f.cred, stopped.ID)
	if err != nil || claimed.State != "resuming" || claimed.Generation != stopped.Generation+1 {
		t.Fatalf("other store could not observe the durable claim: %+v %v", claimed, err)
	}
	assertResumeIdentity(t, stopped, claimed)
	assertResumeContendersBlocked(t, ctx, f, other, request, claimed, port)
	fenced, err := other.RecoverUnknown(ctx, f.cred, resumeFixtureRequest(claimed, "fence-resume"))
	if err != nil || fenced.State != "unknown" || fenced.OwnerID != "" || fenced.Generation != claimed.Generation+1 {
		t.Fatalf("reconciliation did not fence the in-flight owner: %+v %v", fenced, err)
	}
	close(acknowledge)
	select {
	case result := <-done:
		if !errors.Is(result.err, ErrOutcomeUnknown) || result.binding.State == "ready" {
			t.Fatalf("late acknowledgement published successful resume: %+v %v", result.binding, result.err)
		}
	case <-ctx.Done():
		t.Fatal("late resume acknowledgement did not settle")
	}
	assertResumeIdentity(t, stopped, fenced)
	got, _ := readBindingHost(t, f, stopped.ID)
	if got.State != "unknown" || got.Generation != fenced.Generation || got.OwnerID != fenced.OwnerID {
		t.Fatalf("late acknowledgement mutated the fenced binding: %+v", got)
	}
	assertResumeIdentity(t, stopped, got)
	if _, err := other.Resume(ctx, f.cred, resumeFixtureRequest(got, "retry-unknown")); err == nil {
		t.Fatal("an unknown native resume was eligible for replay")
	}
	assertResumePortCalls(t, port, 1)
}

func assertResumeContendersBlocked(t *testing.T, ctx context.Context, f ledgerFixture, other *BindingProducer,
	request BindingRequest, claimed Binding, port *countedResumePort) {
	t.Helper()
	if got, err := other.Resume(ctx, f.cred, request); err == nil || got.State == "ready" {
		t.Fatalf("in-flight original key became successful: %+v %v", got, err)
	}
	if got, err := other.Resume(ctx, f.cred, resumeFixtureRequest(claimed, "second-claim")); err == nil || got.State == "ready" {
		t.Fatalf("second owner resumed an in-flight binding: %+v %v", got, err)
	}
	if _, err := other.RunTextTurn(ctx, f.cred, turnFixtureRequest(claimed, 1, "premature prompt")); err == nil {
		t.Fatal("prompt was admitted while resume was pending")
	}
	assertResumePortCalls(t, port, 1)
}

func TestBindingResumeRejectsStaleGenerationAndHostScope(t *testing.T) {
	f, _, stopped := releasedDshBinding(t, newCountedResumePort(true))
	port := newCountedResumePort(true)
	owner := newResumeProducer(t, f.db, stopped.Config, port)
	ready, err := owner.Resume(t.Context(), f.cred, resumeFixtureRequest(stopped, "advance-generation"))
	if err != nil {
		t.Fatal(err)
	}
	released, err := owner.Release(t.Context(), f.cred, resumeFixtureRequest(ready, "release-new-owner"))
	if err != nil || released.State != "released" {
		t.Fatalf("second release: %+v %v", released, err)
	}
	for _, scenario := range []struct {
		name          string
		changeConfig  func(*BindingConfig)
		oldGeneration bool
	}{
		{name: "stale-generation", oldGeneration: true},
		{name: "wrong-storage", changeConfig: func(c *BindingConfig) { c.ResumeScope.StorageID = "other-store" }},
		{name: "wrong-authority", changeConfig: func(c *BindingConfig) { c.ResumeScope.AuthorityID = "other-auth" }},
		{name: "wrong-directory", changeConfig: func(c *BindingConfig) { c.WorkspaceFingerprint = "other-directory" }},
		{name: "wrong-node", changeConfig: func(c *BindingConfig) { c.Target.NodeID = "other-node" }},
		{name: "wrong-instance", changeConfig: func(c *BindingConfig) { c.Target.InstanceID = "other-instance" }},
		{name: "blank-storage", changeConfig: func(c *BindingConfig) { c.ResumeScope.StorageID = "" }},
		{name: "blank-authority", changeConfig: func(c *BindingConfig) { c.ResumeScope.AuthorityID = "" }},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			config := stopped.Config
			if scenario.changeConfig != nil {
				scenario.changeConfig(&config)
			}
			p, err := NewBindingProducer(f.db, config, port)
			if err != nil {
				if !errors.Is(err, ErrInvalid) || config.ResumeScope.StorageID != "" && config.ResumeScope.AuthorityID != "" {
					t.Fatal(err)
				}
				assertResumePortCalls(t, port, 1)
				return
			}
			request := resumeFixtureRequest(released, scenario.name)
			if scenario.oldGeneration {
				request.Generation = stopped.Generation
			}
			if _, err := p.Resume(t.Context(), f.cred, request); err == nil {
				t.Fatal("resume accepted stale identity or mismatched host scope")
			}
			assertResumePortCalls(t, port, 1)
			if got, _ := readBindingHost(t, f, released.ID); got != released {
				t.Fatal("rejected resume changed the binding")
			}
		})
	}
}

func TestBindingResumeRequiresMatchingOrderlyStopAndNativeID(t *testing.T) {
	for _, scenario := range []string{"tree-stop-alone", "close-ack-alone", "wrong-stop-owner", "missing-native-identity", "wrong-native-owner"} {
		t.Run(scenario, func(t *testing.T) {
			f, _, stopped := releasedDshBinding(t, newCountedResumePort(scenario != "tree-stop-alone"))
			before, command := readBindingHost(t, f, stopped.ID)
			if scenario != "tree-stop-alone" {
				// Model restored records with incomplete stop or ownership evidence.
				err := f.db.Update(t.Context(), func(tx *store.Tx) error {
					switch scenario {
					case "missing-native-identity":
						before.NativeID = NativeSessionID{}
						return tx.Put(kindBinding, before.ID, before)
					case "wrong-native-owner":
						return tx.Put(kindBindingNative, bindingNativeKey(before.Config, before.NativeID), "different-binding")
					case "close-ack-alone":
						command.Stop.TreeStopped = false
					case "wrong-stop-owner":
						command.Stop.OwnerID = "other-owner"
					}
					return tx.Put(kindBindingCommand, command.ID, command)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			port := newCountedResumePort(true)
			p := newResumeProducer(t, f.db, stopped.Config, port)
			if got, err := p.Resume(t.Context(), f.cred, resumeFixtureRequest(before, scenario)); err == nil || got.State == "ready" {
				t.Fatalf("resume used inadequate stop proof or session identity: %+v %v", got, err)
			}
			assertResumePortCalls(t, port, 0)
			if after, _ := readBindingHost(t, f, stopped.ID); after != before {
				t.Fatal("inadmissible resume changed the released binding")
			}
		})
	}
}

func TestBindingResumePreservesExistingTurnReceipts(t *testing.T) {
	for _, status := range []string{"pending", "unknown", "completed"} {
		t.Run(status, func(t *testing.T) {
			f, _, stopped := releasedDshBinding(t, newCountedResumePort(true))
			previous := TurnResult{TaskID: stopped.TaskID, RunID: stopped.RunID, BindingID: stopped.ID,
				RunGeneration: stopped.RunGeneration, BindingGeneration: stopped.Generation, NativeID: stopped.NativeID,
				Ordinal: 1, Status: status}
			if status == "completed" {
				previous.Text = "prior result"
				previous.NativeRequestID = 3
			}
			key := turnResultKey(stopped.ID, previous.Ordinal)
			if err := f.db.Update(t.Context(), func(tx *store.Tx) error {
				commands, err := store.List[BindingCommand](tx, kindBindingCommand)
				if err != nil {
					return err
				}
				for _, command := range commands {
					if command.BindingID == stopped.ID && command.Operation == "create" {
						previous.OpenCommandID = command.ID
					}
				}
				return putNew(tx, kindTurnResult, key, previous)
			}); err != nil {
				t.Fatal(err)
			}

			port := newCountedResumePort(true)
			p := newResumeProducer(t, f.db, stopped.Config, port)
			got, err := p.Resume(t.Context(), f.cred, resumeFixtureRequest(stopped, "resume-with-prior-turn"))
			persisted, _ := readBindingHost(t, f, stopped.ID)
			want := ErrOutcomeUnknown
			if status == "completed" {
				want = ErrConflict
			}
			if !errors.Is(err, want) || got != (Binding{}) || persisted != stopped {
				t.Fatalf("existing turn allowed a resume claim: %+v %v", got, err)
			}
			assertResumePortCalls(t, port, 0)
			var retained TurnResult
			if err := f.db.View(t.Context(), func(tx *store.Tx) error {
				return tx.Get(kindTurnResult, key, &retained)
			}); err != nil || retained != previous {
				t.Fatalf("resume changed prior turn evidence: %+v %v", retained, err)
			}
		})
	}
}

func TestBindingResumeLostResponseIsQuarantinedAcrossReopen(t *testing.T) {
	f, _, stopped := releasedDshBinding(t, newCountedResumePort(true))
	port := newCountedResumePort(true)
	port.resume = func(context.Context, NativeCreate, NativeSessionID) (NativeCreation, error) {
		return NativeCreation{Outcome: "unknown"}, io.ErrUnexpectedEOF
	}
	producer := newResumeProducer(t, f.db, stopped.Config, port)
	request := resumeFixtureRequest(stopped, "lost-ack")
	if got, err := producer.Resume(t.Context(), f.cred, request); !errors.Is(err, ErrOutcomeUnknown) || got.State == "ready" {
		t.Fatalf("lost acknowledgement became a definitive resume: %+v %v", got, err)
	}
	reopenFixture(t, &f)
	unknown, command := readBindingHost(t, f, stopped.ID)
	assertResumeIdentity(t, stopped, unknown)
	if unknown.State != "unknown" || unknown.Generation != stopped.Generation+1 || command.Operation != "resume" || command.State != "unknown" {
		t.Fatalf("reopen lost the unknown native outcome: %+v %+v", unknown, command)
	}
	reopened := newResumeProducer(t, f.db, stopped.Config, port)
	for _, retry := range []BindingRequest{request, resumeFixtureRequest(unknown, "resume-with-new-key")} {
		if got, err := reopened.Resume(t.Context(), f.cred, retry); err == nil || got.State == "ready" {
			t.Fatalf("an ambiguous send allowed a resume retry: %+v %v", got, err)
		}
	}
	assertResumePortCalls(t, port, 1)
}

func TestBindingResumeRechecksGrantAndQuarantinesConfirmationWriteFailure(t *testing.T) {
	for _, scenario := range []string{"revoked-before-send", "revoked-after-send", "confirmation-write-failure"} {
		t.Run(scenario, func(t *testing.T) {
			f, _, stopped := releasedDshBinding(t, newCountedResumePort(true))
			port := newCountedResumePort(true)
			revoke := func(ctx context.Context) error {
				grant := f.config
				grant.Enabled = false
				_, err := f.manager.ConfigureGrant(ctx, grant, stopped.AuthorizationVersion)
				return err
			}
			switch scenario {
			case "revoked-before-send":
				if err := revoke(t.Context()); err != nil {
					t.Fatal(err)
				}
			case "revoked-after-send":
				port.resume = func(ctx context.Context, call NativeCreate, id NativeSessionID) (NativeCreation, error) {
					return NativeCreation{Outcome: "confirmed", ID: id, Effective: call.Config}, revoke(ctx)
				}
			case "confirmation-write-failure":
				bindingSQL(t, f.path, `CREATE TRIGGER fixture_fail_resume_confirmation BEFORE UPDATE ON records
 WHEN NEW.kind='runtime.binding' AND json_extract(NEW.data,'$.state')='ready'
 BEGIN SELECT RAISE(ABORT,'fixture resume confirmation failure'); END`)
			}
			p := newResumeProducer(t, f.db, stopped.Config, port)
			got, err := p.Resume(t.Context(), f.cred, resumeFixtureRequest(stopped, scenario))
			persisted, _ := readBindingHost(t, f, stopped.ID)
			if scenario == "revoked-before-send" {
				if !errors.Is(err, ErrForbidden) || persisted != stopped {
					t.Fatalf("revoked grant changed the release: %+v %v", persisted, err)
				}
				assertResumePortCalls(t, port, 0)
				return
			}
			if !errors.Is(err, ErrOutcomeUnknown) || got.State == "ready" || persisted.State != "unknown" {
				t.Fatalf("uncommitted confirmation was published: %+v %+v %v", got, persisted, err)
			}
			if scenario == "revoked-after-send" && (got.NativeID.Value != "" || !errors.Is(err, ErrForbidden)) {
				t.Fatalf("revoked caller received information about an observed session: %+v %v", got, err)
			}
			assertResumeIdentity(t, stopped, persisted)
			assertResumePortCalls(t, port, 1)
		})
	}
}

func TestDshFollowupPersistsExactInputBeforePrompt(t *testing.T) {
	ctx := t.Context()
	f, _, binding := releasedDshBinding(t, newCountedResumePort(true))
	firstPort := newCountedResumePort(true)
	firstPort.run = func(context.Context, Binding, string) (TerminalTurn, error) {
		return TerminalTurn{NativeRequestID: 3, Status: "completed", Text: "first answer"}, nil
	}
	first := newResumeProducer(t, f.db, binding.Config, firstPort)
	ready, err := first.Resume(ctx, f.cred, resumeFixtureRequest(binding, "first-with-input"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.RunTextTurn(ctx, f.cred, turnFixtureRequest(ready, 1, "first question")); err != nil {
		t.Fatal(err)
	}
	released, err := first.Release(ctx, f.cred, resumeFixtureRequest(ready, "first-with-input-release"))
	if err != nil {
		t.Fatal(err)
	}

	port := newCountedResumePort(true)
	owner := newResumeProducer(t, f.db, released.Config, port)
	opened, err := owner.Resume(ctx, f.cred, resumeFixtureRequest(released, "second-with-input"))
	if err != nil {
		t.Fatal(err)
	}
	port.run = func(ctx context.Context, current Binding, input string) (TerminalTurn, error) {
		turns, err := f.ledger.ReadTurnResults(ctx, f.cred, current.ID)
		if err != nil || len(turns) != 2 {
			t.Fatalf("read pending follow-up: %v (%d turns)", err, len(turns))
		}
		intent := turns[1]
		if intent.Status != "pending" || intent.Text != "" || !sameTurnScope(intent, opened, 2) ||
			intent.OpenCommandID != opened.CommandID || intent.InputSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(input))) {
			t.Fatalf("native prompt lacks matching durable intent: %+v", intent)
		}
		return TerminalTurn{}, io.ErrUnexpectedEOF
	}
	_, err = owner.RunTextTurn(ctx, f.cred, turnFixtureRequest(opened, 2, "第二问\n"))
	if !errors.Is(err, ErrOutcomeUnknown) || port.turns.Load() != 1 {
		t.Fatalf("lost follow-up: %v, native calls: %d", err, port.turns.Load())
	}
}
