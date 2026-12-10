package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

func boundInterviewFixture(t *testing.T) (*Service, Actor, domain.Requirement, domain.InitializationRequest) {
	t.Helper()
	s, owner, source := initFixture(t)
	source.RevisionErr = gitops.ErrUnborn
	ctx := context.Background()
	raw, err := s.CreateRequirement(ctx, owner, "requirement", domain.Requirement{
		Title: "Reading timer", Body: "Record elapsed time for each reading.",
	})
	requirement := decodeTest[domain.Requirement](t, raw, err)
	c, err := (Coordination{s}).Context(ctx, owner, domain.WorkContextQuery{
		Anchor: domain.WorkAnchor{Kind: "requirement", ID: requirement.ID}, Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, owner, requirement, domain.InitializationRequest{
		Kind: "new", SourceRequirement: &c.Current.Reference,
	}
}

func readyBoundInterview(t *testing.T, s *Service, initialization domain.Initialization) PlanningOutcome {
	t.Helper()
	r := initResult(t, s, true)
	r.Facts, r.InspectedPaths = []domain.AnalysisEvidence{}, []string{}
	r.Baseline.AllowedRoots = []string{"."}
	r.OperationID, r.Generation = initialization.OperationID, initialization.OperationGeneration
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return PlanningOutcome{Output: string(raw), TreeStopped: true, ElapsedSeconds: 2}
}

func TestBoundInterviewDistinguishesExistingSourceFromReadFailure(t *testing.T) {
	for _, check := range []struct {
		name string
		err  error
		code string
	}{
		{name: "fixed commit", code: "existing_source_required"},
		{name: "read failed", err: errors.New("cannot read ref"), code: "analysis_input"},
	} {
		t.Run(check.name, func(t *testing.T) {
			ctx := context.Background()
			s, owner, requirement, request := boundInterviewFixture(t)
			s.Source.(*analysisSourceFake).RevisionErr = check.err
			_, err := s.RequestInitialization(ctx, owner, "start", request)
			var problem *domain.Error
			if !errors.As(err, &problem) || problem.Code != check.code {
				t.Fatalf("expected %s, got %v", check.code, err)
			}
			snapshot, err := s.Snapshot(ctx, owner)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Initialization.Version != 0 || len(snapshot.Tasks) != 0 ||
				len(snapshot.Requirements) != 1 || snapshot.Requirements[0].ID != requirement.ID {
				t.Fatal("rejected interview changed the project or selected source")
			}
		})
	}
}

func TestBoundInterviewRejectsStaleReviewAndReplay(t *testing.T) {
	for _, change := range []string{"revise", "withdraw"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			s, owner, requirement, request := boundInterviewFixture(t)
			raw, err := s.RequestInitialization(ctx, owner, "start", request)
			started := decodeTest[domain.Initialization](t, raw, err)
			outcome := readyBoundInterview(t, s, started)
			w := InitializationWorker{Service: s, Executor: planningExecFunc(func(_ context.Context, _, prompt string) (PlanningOutcome, error) {
				if !strings.Contains(prompt, requirement.Body) {
					t.Fatal("authoritative requirement was absent from the interview input")
				}
				return outcome, nil
			})}
			if err = w.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			ready, err := s.Initialization(ctx, owner)
			if err != nil || ready.Status != "awaiting_owner" || ready.Digest == "" {
				t.Fatalf("bound interview should be ready (%s): %v", ready.Detail, err)
			}
			review := domain.InitializationConfirm{ExpectedVersion: ready.Version, Digest: ready.Digest}
			edit := domain.RequirementEdit{ExpectedVersion: requirement.Version, Reason: "Changed sample"}
			if change == "revise" {
				edit.Title, edit.Body = requirement.Title, "Require a separate timer per reader."
			}
			if _, err = s.EditRequirement(ctx, owner, "edit", requirement.ID, change, edit); err != nil {
				t.Fatal(err)
			}
			if _, err = s.RequestInitialization(ctx, owner, "start", request); !errors.Is(err, errInitializationRequirement) {
				t.Fatalf("stale selection replay: %v", err)
			}
			if _, err = s.ConfirmInitialization(ctx, owner, "confirm", review); !errors.Is(err, errInitializationRequirement) {
				t.Fatalf("stale confirmation: %v", err)
			}
			now, err := s.Initialization(ctx, owner)
			if err != nil || now.ApprovedVersion != 0 || now.Digest != ready.Digest ||
				now.SourceRequirement == nil || *now.SourceRequirement != *ready.SourceRequirement {
				t.Fatalf("old initialization must retain its binding without approval: %v", err)
			}
		})
	}
}

func TestBoundInterviewDiscardsResultIfSourceChangesWhileRunning(t *testing.T) {
	ctx := context.Background()
	s, owner, requirement, request := boundInterviewFixture(t)
	raw, err := s.RequestInitialization(ctx, owner, "start", request)
	started := decodeTest[domain.Initialization](t, raw, err)
	outcome := readyBoundInterview(t, s, started)
	w := InitializationWorker{Service: s, Executor: planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
		_, err := s.EditRequirement(ctx, owner, "edit", requirement.ID, "withdraw", domain.RequirementEdit{
			ExpectedVersion: requirement.Version, Reason: "Changed while observed",
		})
		return outcome, err
	})}
	if err = w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	now, err := s.Initialization(ctx, owner)
	if err != nil || now.OperationState != "failed" || now.Result != nil || now.Digest != "" ||
		now.Status != "draft" || now.SourceRequirement.ContentRevision != 1 {
		t.Fatalf("stale result should not enter review or queue another attempt: %+v, %v", now, err)
	}
	if limited := safeInitialization(now); limited.SourceRequirement != nil || limited.Result != nil || limited.OperationID != "" {
		t.Fatalf("limited response exposed a bound interview: %+v", limited)
	}
}

func TestBoundInterviewSourceSelectionAndReadRequireOwner(t *testing.T) {
	ctx := context.Background()
	s, owner, requirement, request := boundInterviewFixture(t)
	_, _, _, foreign := boundInterviewFixture(t)
	wrong := *request.SourceRequirement
	wrong.Stamp = foreign.SourceRequirement.Stamp
	if _, err := s.RequestInitialization(ctx, owner, "foreign", domain.InitializationRequest{
		Kind: "new", SourceRequirement: &wrong,
	}); !errors.Is(err, errInitializationRequirement) {
		t.Fatalf("foreign selection must be refused: %v", err)
	}
	raw, err := s.CreateChatCredential(ctx, owner, "chat", domain.ChatCredentialRequest{Name: "Local chat"})
	grant := decodeTest[domain.ChatCredentialGrant](t, raw, err)
	chat, err := s.Authenticate(ctx, grant.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RequestInitialization(ctx, chat, "open", request); err == nil {
		t.Fatal("limited chat admitted an Owner selection")
	}
	raw, err = s.RequestInitialization(ctx, owner, "owner-start", request)
	started := decodeTest[domain.Initialization](t, raw, err)
	outcome := readyBoundInterview(t, s, started)
	var result domain.InitializationResult
	if err := json.Unmarshal([]byte(outcome.Output), &result); err != nil {
		t.Fatal(err)
	}
	result.Baseline.Requirements = requirement.Body
	w := InitializationWorker{Service: s, Executor: initExecutor(result)}
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	limited, err := s.Initialization(ctx, chat)
	if err != nil || limited.Status != "awaiting_owner" || limited.SourceRequirement != nil || limited.Result != nil {
		t.Fatalf("limited projection exposed private interview context: %+v, %v", limited, err)
	}
}

func TestBoundInterviewRefusesWithdrawnSourceBeforeLaunch(t *testing.T) {
	ctx := context.Background()
	s, a, requirement, request := boundInterviewFixture(t)
	raw, err := s.RequestInitialization(ctx, a, "start", request)
	started := decodeTest[domain.Initialization](t, raw, err)
	if _, err := s.EditRequirement(ctx, a, "withdraw", requirement.ID, "withdraw", domain.RequirementEdit{
		ExpectedVersion: requirement.Version, Reason: "Withdraw before launch",
	}); err != nil {
		t.Fatal(err)
	}
	worker := InitializationWorker{Service: s, Executor: planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
		t.Fatal("a withdrawn source reached the executor")
		return PlanningOutcome{}, nil
	})}
	if err := worker.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := s.Snapshot(ctx, a)
	if err != nil || state.Initialization.OperationState != "rejected" || state.Project.ReservedSeconds != 0 ||
		state.Initialization.SourceRequirement == nil || *state.Initialization.SourceRequirement != *started.SourceRequirement {
		t.Fatalf("rejected operation did not preserve its provenance or accounting: %v", err)
	}
}

func TestBoundInterviewReadbackMarksMissingArchivedRequirement(t *testing.T) {
	ctx := context.Background()
	s, a, requirement, request := boundInterviewFixture(t)
	raw, err := s.RequestInitialization(ctx, a, "start", request)
	started := decodeTest[domain.Initialization](t, raw, err)
	worker := InitializationWorker{Service: s, Executor: planningExecFunc(func(context.Context, string, string) (PlanningOutcome, error) {
		return readyBoundInterview(t, s, started), nil
	})}
	if err := worker.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	ready, err := s.Initialization(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = s.ConfirmInitialization(ctx, a, "confirm", domain.InitializationConfirm{ExpectedVersion: ready.Version, Digest: ready.Digest})
	confirmed := decodeTest[domain.Initialization](t, raw, err)
	if err := s.DB.Update(ctx, func(tx *store.Tx) error {
		return tx.Delete("requirement_revision", requirementRevisionID(requirement.ID, 1))
	}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Snapshot(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	current := snapshot.Initialization
	if snapshot.InitializationSourceVerified == nil || *snapshot.InitializationSourceVerified ||
		current.Status != "initialized" || current.ApprovedDigest != confirmed.ApprovedDigest ||
		*current.SourceRequirement != *confirmed.SourceRequirement {
		t.Fatal("readback must retain the original confirmation while marking the missing source")
	}
}
