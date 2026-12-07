package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestDSHPreparationPersistsExactScopeWithoutOpeningSecondTurn(t *testing.T) {
	ctx := t.Context()
	f, p, prepared, port, origin := prepareAssignedDSHFixture(t)
	if err := f.ledger.RecordDSHAssignment(ctx, f.cred, origin, prepared.ID); err != nil {
		t.Fatal(err)
	}
	first, err := p.Produce(ctx, f.cred, prepared.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.RunTextTurn(ctx, f.cred, turnFixtureRequest(first, 1, "first marker")); err != nil {
		t.Fatal(err)
	}
	stopped, err := p.Release(ctx, f.cred, resumeFixtureRequest(first, "stop-first"))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := f.ledger.ReadDSHAssignmentEvidence(ctx, f.cred, stopped.ID)
	if err != nil {
		t.Fatal(err)
	}
	hash := func(text string) string { sum := sha256.Sum256([]byte(text)); return hex.EncodeToString(sum[:]) }
	const input = "second marker  \n"
	record := domain.DSHResumeAuthorization{ID: "resume-authorization", TaskID: origin.TaskID, State: domain.DSHResumeAuthorized,
		Evidence: domain.DSHResumeEvidence{LinkRevision: 1, LocalProofDigest: proof.Digest, NativeSessionDigest: hash(stopped.NativeID.Value),
			Scope: domain.DSHBindingLinkRequest{NodeID: origin.NodeID, RunID: origin.RunID, RunGeneration: origin.RunGeneration, RunVersion: origin.RunVersion + 1, TaskVersion: 2,
				BindingID: stopped.ID, BindingVersion: stopped.Version, BindingGeneration: stopped.Generation}},
		Followup: domain.DSHFollowupConfirmation{ID: "exact-confirmation", State: domain.DSHFollowupPrepareTaken, InputSHA256: hash(input), ExpiresAtMS: time.Now().Add(time.Minute).UnixMilli()}}
	for _, change := range []func(*domain.DSHResumeAuthorization){
		func(r *domain.DSHResumeAuthorization) { r.Followup.ExpiresAtMS = time.Now().UnixMilli() },
		func(r *domain.DSHResumeAuthorization) { r.Followup.InputSHA256 = hash("second marker") },
		func(r *domain.DSHResumeAuthorization) { r.Evidence.Scope.BindingGeneration++ },
		func(r *domain.DSHResumeAuthorization) { r.Evidence.Scope.NodeID = "different-node" },
		func(r *domain.DSHResumeAuthorization) { r.Evidence.Scope.RunID = "other-run" },
		func(r *domain.DSHResumeAuthorization) { r.Followup.State = domain.DSHFollowupClaimed },
	} {
		changed := record
		change(&changed)
		if err := f.ledger.PrepareDSHFollowup(ctx, f.cred, changed, input); err == nil {
			t.Fatal("different scope prepared")
		}
	}
	if err := f.ledger.PrepareDSHFollowup(ctx, f.cred, record, input); err != nil {
		t.Fatal(err)
	}
	reopenFixture(t, &f)
	view, err := f.ledger.ReadDSHAssignedResume(ctx, f.cred, stopped.ID)
	if err != nil || view.Preparation == nil {
		t.Fatalf("cold preparation: %v", err)
	}
	got := view.Preparation
	if got.AuthorizationID != record.ID || got.ConfirmationID != record.Followup.ID || got.InputSHA256 != hash(input) || got.Evidence != record.Evidence ||
		got.Ordinal != 2 || got.TargetGeneration != 2 || len(view.Turns) != 1 || view.NativeOutcome != "no_local_intent" {
		t.Fatal(view)
	}
	if err := f.ledger.PrepareDSHFollowup(ctx, f.cred, record, input); !errors.Is(err, ErrConflict) {
		t.Fatal("duplicate preparation", err)
	}
	if _, err := f.ledger.NextDshTurn(ctx, f.cred, stopped.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal("preparation gave native prompt authority", err)
	}
	if port.resumes.Load() != 0 || port.turns.Load() != 1 || port.creates.Load() != 1 {
		t.Fatal("preparing changed native call counts")
	}
}
