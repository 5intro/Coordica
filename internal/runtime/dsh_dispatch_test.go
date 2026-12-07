package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"coordica/internal/domain"
)

const dispatchTestBody = "second input \n"

func prepareDispatchReceiptFixture(t *testing.T) (ledgerFixture, *BindingProducer, *countedResumePort, Binding, domain.DSHResumeAuthorization, DSHAssignedResume) {
	t.Helper()
	ctx := t.Context()
	f, first, prepared, _, origin := prepareAssignedDSHFixture(t)
	if err := f.ledger.RecordDSHAssignment(ctx, f.cred, origin, prepared.ID); err != nil {
		t.Fatal(err)
	}
	b, err := first.Produce(ctx, f.cred, prepared.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = first.RunTextTurn(ctx, f.cred, turnFixtureRequest(b, 1, "first input")); err != nil {
		t.Fatal(err)
	}
	b, err = first.Release(ctx, f.cred, resumeFixtureRequest(b, "close-one"))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := f.ledger.ReadDSHAssignmentEvidence(ctx, f.cred, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	hash := func(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
	body := dispatchTestBody
	r := domain.DSHResumeAuthorization{ID: "code-owned-grant", TaskID: origin.TaskID, State: domain.DSHResumeAuthorized,
		Evidence: domain.DSHResumeEvidence{LinkRevision: 1, LocalProofDigest: proof.Digest, NativeSessionDigest: hash(b.NativeID.Value),
			Scope: domain.DSHBindingLinkRequest{RunID: origin.RunID, NodeID: origin.NodeID, RunGeneration: origin.RunGeneration,
				RunVersion: origin.RunVersion + 1, TaskVersion: 2, BindingID: b.ID, BindingVersion: b.Version, BindingGeneration: b.Generation}},
		Followup: domain.DSHFollowupConfirmation{ID: "exact-input", InputSHA256: hash(body), State: domain.DSHFollowupPrepareTaken, ExpiresAtMS: time.Now().Add(time.Minute).UnixMilli()}}
	if err = f.ledger.PrepareDSHFollowup(ctx, f.cred, r, body); err != nil {
		t.Fatal(err)
	}
	r.Followup.ResourceHold = domain.DSHFollowupResourceHold{ID: "exact-hold", State: domain.DSHResourcesCommitted, Seconds: 25, UntilMS: time.Now().Add(25 * time.Second).UnixMilli()}
	r.Followup.Dispatch = domain.DSHFollowupDispatch{ID: "exact-dispatch", State: domain.DSHDispatchTaken, TargetGeneration: 2}
	ref := r.DispatchClaim()
	assigned := DSHAssignedResume{AuthorizationID: r.ID, ProofDigest: proof.Digest, Dispatch: ref, DispatchUntilMS: r.Followup.ResourceHold.UntilMS}
	port := newCountedResumePort(true)
	owner := newResumeProducer(t, f.db, b.Config, port)
	return f, owner, port, b, r, assigned
}

func TestAssignedDSHDispatchNeedsExactPreparationAndMakesOneDurableTurn(t *testing.T) {
	ctx := t.Context()
	f, owner, port, b, r, assigned := prepareDispatchReceiptFixture(t)
	ref, body := r.DispatchClaim(), dispatchTestBody
	open := resumeFixtureRequest(b, "dispatch-open")
	bad := assigned
	bad.Dispatch.Evidence.Scope.NodeID = "wrong-node"
	if _, err := owner.ResumeAssignedDSH(ctx, f.cred, open, bad); err == nil {
		t.Fatal("open with wrong original node")
	}
	opened, err := owner.ResumeAssignedDSH(ctx, f.cred, open, assigned)
	if err != nil {
		t.Fatal(err)
	}
	req := turnFixtureRequest(opened, 2, body)
	if _, err = owner.RunTextTurn(ctx, f.cred, req); !errors.Is(err, ErrForbidden) {
		t.Fatal("ordinary turn admitted", err)
	}
	changed := req
	changed.Text = "second input"
	if _, err = owner.RunAssignedDSHFollowup(ctx, f.cred, changed, ref); err == nil {
		t.Fatal("changed bytes admitted")
	}
	foreign := ref
	foreign.HoldID = "different-reservation"
	if _, err = owner.RunAssignedDSHFollowup(ctx, f.cred, req, foreign); err == nil {
		t.Fatal("other hold admitted")
	}
	port.run = func(_ context.Context, current Binding, text string) (TerminalTurn, error) {
		rows, err := f.ledger.ReadTurnResults(ctx, f.cred, current.ID)
		if err != nil || len(rows) != 2 || rows[0].ReleaseCommandID != b.CommandID || rows[1].Status != "pending" ||
			rows[1].OpenCommandID != opened.CommandID || rows[1].BindingGeneration != 2 || rows[1].InputSHA256 != ref.InputSHA256 || text != body {
			t.Fatalf("native prompt preceded its durable intent: %+v %v", rows, err)
		}
		return TerminalTurn{}, ErrOutcomeUnknown
	}
	_, err = owner.RunAssignedDSHFollowup(ctx, f.cred, req, ref)
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatal(err)
	}
	if _, err = owner.RunAssignedDSHFollowup(ctx, f.cred, req, ref); err == nil {
		t.Fatal("resent an unknown turn")
	}
	if _, err = owner.Release(ctx, f.cred, resumeFixtureRequest(opened, "close-two")); err != nil {
		t.Fatal(err)
	}
	reopenFixture(t, &f)
	view, err := f.ledger.ReadDSHAssignedResume(ctx, f.cred, b.ID)
	if err != nil || len(view.Turns) != 2 || view.Turns[0].Status != "completed" || view.Turns[1].Status != "unknown" ||
		view.Turns[1].ReleaseCommandID != view.ReleaseID || port.turns.Load() != 1 {
		t.Fatal(view, err)
	}
}

func TestDSHOriginalDispatchReportRequiresMatchingTerminalAndStoppedGeneration(t *testing.T) {
	ctx := t.Context()
	f, owner, port, b, r, assigned := prepareDispatchReceiptFixture(t)
	opened, err := owner.ResumeAssignedDSH(ctx, f.cred, resumeFixtureRequest(b, "open-report"), assigned)
	if err != nil {
		t.Fatal(err)
	}
	port.run = func(context.Context, Binding, string) (TerminalTurn, error) {
		return TerminalTurn{NativeRequestID: 3, Status: "completed", Text: "second answer"}, nil
	}
	if _, err = owner.RunAssignedDSHFollowup(ctx, f.cred, turnFixtureRequest(opened, 2, dispatchTestBody), r.DispatchClaim()); err != nil {
		t.Fatal(err)
	}
	cmd := domain.DSHDispatchCommand{Claim: r.DispatchClaim(), OpenCommandID: opened.CommandID}
	origin, err := f.ledger.ReadDSHAssignedResume(ctx, f.cred, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if report, err := f.ledger.RecordDSHDispatchResult(ctx, f.cred, r, cmd, origin.Origin, 2); err != nil || report.Receipt.Status != "unknown" {
		t.Fatal(report, err)
	}
	released, err := owner.Release(ctx, f.cred, resumeFixtureRequest(opened, "close-report"))
	if err != nil {
		t.Fatal(err)
	}
	// A crash before recording the metered report cannot be recovered by
	// substituting elapsed time from the later read.
	view, err := f.ledger.ReadDSHAssignedResume(ctx, f.cred, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := view.OriginalDispatchReport(r); err != nil || got != nil {
		t.Fatal(got, err)
	}
	good, err := f.ledger.RecordDSHDispatchResult(ctx, f.cred, r, cmd, origin.Origin, 2)
	if err != nil || good.Receipt.Status != "completed" || good.Receipt.ReleaseID != released.CommandID || good.Receipt.UsedSeconds != 2 {
		t.Fatal(good, err)
	}
	if _, err = f.ledger.RecordDSHDispatchResult(ctx, f.cred, r, cmd, origin.Origin, 8); !errors.Is(err, ErrConflict) {
		t.Fatal("replaced original meter", err)
	}
	reopenFixture(t, &f)
	for range 2 {
		view, err = f.ledger.ReadDSHAssignedResume(ctx, f.cred, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		report, err := view.OriginalDispatchReport(r)
		if err != nil || report == nil || *report != good || len(view.Turns) != 2 || view.Turns[0].ReleaseCommandID != b.CommandID || port.turns.Load() != 1 {
			t.Fatal(report, err)
		}
	}
	for _, change := range []func(*DSHAssignedResumeView, *domain.DSHResumeAuthorization){
		func(_ *DSHAssignedResumeView, r *domain.DSHResumeAuthorization) { r.TaskID = "another-task" },
		func(_ *DSHAssignedResumeView, r *domain.DSHResumeAuthorization) {
			r.Evidence.Scope.RunID = "another-run"
		},
		func(_ *DSHAssignedResumeView, r *domain.DSHResumeAuthorization) {
			r.Evidence.Scope.NodeID = "another-node"
		},
		func(_ *DSHAssignedResumeView, r *domain.DSHResumeAuthorization) { r.Followup.InputSHA256 = "different" },
		func(v *DSHAssignedResumeView, _ *domain.DSHResumeAuthorization) { v.Binding.Generation++ },
		func(v *DSHAssignedResumeView, _ *domain.DSHResumeAuthorization) { v.Binding.CleanupStopped = false },
		func(v *DSHAssignedResumeView, _ *domain.DSHResumeAuthorization) { v.Turns[1].Status = "unknown" },
		func(v *DSHAssignedResumeView, _ *domain.DSHResumeAuthorization) {
			v.Turns[1].ReleaseCommandID = "different"
		},
	} {
		test, record := view, r
		test.Turns = append([]TurnResult(nil), view.Turns...)
		change(&test, &record)
		if result, err := test.OriginalDispatchReport(record); !errors.Is(err, ErrConflict) || result != nil {
			t.Fatal("accepted mismatched evidence", result, err)
		}
	}
}
