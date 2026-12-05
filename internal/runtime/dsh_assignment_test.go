package runtime

import (
	"context"
	"errors"
	"testing"

	"coordica/internal/store"
)

func TestDSHAssignmentEvidenceRequiresOriginAndOriginalReceipts(t *testing.T) {
	for _, status := range []string{"completed", "unknown", "missing_turn", "unrecorded"} {
		t.Run(status, func(t *testing.T) {
			f, producer, prepared, port, origin := prepareAssignedDSHFixture(t)
			ctx := t.Context()
			foreign := origin
			foreign.NodeID = "other-runner"
			if err := f.ledger.RecordDSHAssignment(ctx, f.cred, foreign, prepared.ID); !errors.Is(err, ErrConflict) {
				t.Fatalf("foreign node recorded origin: %v", err)
			}
			if status != "unrecorded" {
				if err := f.ledger.RecordDSHAssignment(ctx, f.cred, origin, prepared.ID); err != nil {
					t.Fatal(err)
				}
				changed := origin
				changed.RunID = "different-run"
				if err := f.ledger.RecordDSHAssignment(ctx, f.cred, changed, prepared.ID); err == nil {
					t.Fatal("assignment origin overwritten")
				}
			}
			if _, err := f.ledger.ReadDSHAssignmentEvidence(ctx, f.cred, prepared.ID); err == nil {
				t.Fatal("accepted evidence before native creation")
			}
			binding, err := producer.Produce(ctx, f.cred, prepared.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.ledger.RecordDSHAssignment(ctx, f.cred, origin, prepared.ID); !errors.Is(err, ErrConflict) {
				t.Fatalf("origin accepted after native creation: %v", err)
			}
			if status == "unknown" {
				port.run = func(context.Context, Binding, string) (TerminalTurn, error) {
					return TerminalTurn{}, ErrOutcomeUnknown
				}
			}
			if status != "missing_turn" {
				_, err := producer.RunTextTurn(ctx, f.cred, turnFixtureRequest(binding, 1, "fixture prompt"))
				if status == "unknown" && !errors.Is(err, ErrOutcomeUnknown) || status != "unknown" && err != nil {
					t.Fatalf("unexpected prompt outcome: %v", err)
				}
			}
			stopped, err := producer.Release(ctx, f.cred, resumeFixtureRequest(binding, "release"))
			if err != nil {
				t.Fatal(err)
			}
			warm, _ := f.ledger.ReadDSHAssignmentEvidence(ctx, f.cred, prepared.ID)
			reopenFixture(t, &f)
			got, err := f.ledger.ReadDSHAssignmentEvidence(ctx, f.cred, prepared.ID)
			if status == "completed" {
				if err != nil || got.Origin != origin || got.Binding != stopped || got.CompletedTurns != 1 ||
					len(got.Digest) != 64 || got != warm {
					t.Fatalf("readback: %+v %v", got, err)
				}
			} else if err == nil || got != (DSHAssignmentProof{}) {
				t.Fatalf("%s became usable evidence: %+v %v", status, got, err)
			}
			if port.creates.Load() != 1 || port.stops.Load() != 1 || port.resumes.Load() != 0 {
				t.Fatal("evidence operation issued native RPCs")
			}
		})
	}
}

func prepareAssignedDSHFixture(t *testing.T) (ledgerFixture, *BindingProducer, Binding, *countedResumePort, DSHAssignmentOrigin) {
	t.Helper()
	f := fixtureLedger(t)
	f.target.InstanceID, f.target.Harness, f.target.Effort = "instance-dsh", "dsh", ""
	f.config.Actions = append(f.config.Actions, SessionControl, StartTurn)
	f.config.Targets = append(f.config.Targets, TargetScope{InstanceID: f.target.InstanceID, NodeID: f.target.NodeID})
	if _, err := f.manager.ConfigureGrant(t.Context(), f.config, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.ConfigureInstance(t.Context(), Instance{ID: f.target.InstanceID, ApplicationID: f.config.ApplicationID,
		NodeID: f.target.NodeID, Harness: "dsh", ConfigRef: "fixture-config-v1", Support: "unknown", Enabled: true}, 0); err != nil {
		t.Fatal(err)
	}
	origin := DSHAssignmentOrigin{TaskID: "center-task", RunID: "center-run", NodeID: f.target.NodeID, TrustScope: "center-authority",
		Base: "commit", Model: "fixture-model", RunGeneration: 3, RunVersion: 1, AuthorizationVersion: 2, PolicyVersion: 1}
	port := newCountedResumePort(true)
	port.run = func(context.Context, Binding, string) (TerminalTurn, error) {
		return TerminalTurn{NativeRequestID: 3, Status: "completed", Text: "fixture result"}, nil
	}
	config := BindingConfig{Target: f.target, InstanceConfigRef: "fixture-config-v1",
		ProfileRef: "assigned-dsh-loopback-v1:" + origin.TrustScope, WorkspaceFingerprint: "original-workspace",
		ProtocolVersion: "acp-v1", ApprovalPolicy: "deny", Sandbox: "external",
		ResumeScope: BindingResumeScope{StorageID: "original-jsonl-root", AuthorityID: "fixture-auth-domain"}}
	producer := newResumeProducer(t, f.db, config, port)
	task := submitFixture(t, f, "assigned-task")
	run := registerFixture(t, f, task, "assigned-local-run")
	prepared := prepareFixture(t, f, producer, task, run)
	port.create = func(ctx context.Context, call NativeCreate) (NativeCreation, error) {
		if err := f.db.View(ctx, func(tx *store.Tx) error {
			var evidence dshAssignmentEvidence
			err := tx.Get(kindDSHAssignment, call.BindingID, &evidence)
			if err == nil && evidence.Origin != origin {
				return ErrConflict
			}
			return nil
		}); err != nil {
			return NativeCreation{}, err
		}
		return NativeCreation{Outcome: "confirmed", ID: NativeSessionID{Harness: "dsh", Value: "fixture-native"}, Effective: call.Config}, nil
	}
	return f, producer, prepared, port, origin
}
