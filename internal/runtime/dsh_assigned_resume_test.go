package runtime

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestDSHAssignedResumePersistsIntentAndRetainsOriginalTurn(t *testing.T) {
	ctx := t.Context()
	f, original, prepared, _, origin := prepareAssignedDSHFixture(t)
	if err := f.ledger.RecordDSHAssignment(ctx, f.cred, origin, prepared.ID); err != nil {
		t.Fatal(err)
	}
	binding, err := original.Produce(ctx, f.cred, prepared.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := original.RunTextTurn(ctx, f.cred, turnFixtureRequest(binding, 1, "fixture prompt")); err != nil {
		t.Fatal(err)
	}
	stopped, err := original.Release(ctx, f.cred, resumeFixtureRequest(binding, "first-release"))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := f.ledger.ReadDSHAssignmentEvidence(ctx, f.cred, stopped.ID)
	if err != nil {
		t.Fatal(err)
	}
	turns, err := f.ledger.ReadTurnResults(ctx, f.cred, stopped.ID)
	if err != nil || len(turns) != 1 {
		t.Fatalf("original turns: %+v (%v)", turns, err)
	}
	if _, err := f.ledger.NextDshTurn(ctx, f.cred, stopped.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("assigned release offered another prompt: %v", err)
	}
	port := newCountedResumePort(true)
	owner := newResumeProducer(t, f.db, stopped.Config, port)
	request := resumeFixtureRequest(stopped, "assigned-resume")
	if _, err := owner.Resume(ctx, f.cred, request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("standalone resume used assigned binding: %v", err)
	}
	authorized := DSHAssignedResume{AuthorizationID: "center-authorization", ProofDigest: proof.Digest}
	forged := authorized
	forged.ProofDigest = digest("another proof")
	if _, err := owner.ResumeAssignedDSH(ctx, f.cred, request, forged); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong proof used assigned binding: %v", err)
	}
	assertResumePortCalls(t, port, 0)
	port.resume = func(ctx context.Context, call NativeCreate, id NativeSessionID) (NativeCreation, error) {
		view, err := f.ledger.ReadDSHAssignedResume(ctx, f.cred, stopped.ID)
		if err != nil || view.Origin != origin || view.AuthorizationID != authorized.AuthorizationID ||
			view.CommandID != call.CommandID || view.Binding.Generation != stopped.Generation+1 || view.NativeOutcome != "unknown" ||
			id != stopped.NativeID || !reflect.DeepEqual(view.Turns, turns) {
			t.Fatalf("native resume did not follow the exact durable intent: %+v (%v)", view, err)
		}
		return NativeCreation{Outcome: "confirmed", ID: id, Effective: call.Config}, nil
	}
	opened, err := owner.ResumeAssignedDSH(ctx, f.cred, request, authorized)
	if err != nil {
		t.Fatal(err)
	}
	assertResumeIdentity(t, stopped, opened)
	if _, err := owner.RunTextTurn(ctx, f.cred, turnFixtureRequest(opened, 2, "separate input")); !errors.Is(err, ErrForbidden) {
		t.Fatalf("resume-only authorization admitted a prompt: %v", err)
	}
	assertResumePortCalls(t, port, 1)
	released, err := owner.Release(ctx, f.cred, resumeFixtureRequest(opened, "resumed-release"))
	if err != nil {
		t.Fatal(err)
	}
	reopenFixture(t, &f)
	view, err := f.ledger.ReadDSHAssignedResume(ctx, f.cred, stopped.ID)
	if err != nil || view.ReleaseID != released.CommandID || view.NativeOutcome != "confirmed" || !reflect.DeepEqual(view.Turns, turns) {
		t.Fatalf("cold resume receipt: %+v (%v)", view, err)
	}
	another := newResumeProducer(t, f.db, stopped.Config, port)
	if _, err := another.ResumeAssignedDSH(ctx, f.cred, request, authorized); err == nil {
		t.Fatal("repeated authorization sent native resume")
	}
	assertResumePortCalls(t, port, 1)
}
