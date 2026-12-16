package app

import (
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestDocumentDelegationUsesOnlyLiveOrdinaryExecution(t *testing.T) {
	f, goal, sources := documentProject(t)
	ctx := t.Context()
	other, err := f.s.CreateRequirement(ctx, f.owner, "outside-goal", domain.Requirement{Title: "Other", Body: "unselected"})
	unselected := decodeTest[domain.Requirement](t, other, err)
	var late documentDelegation
	runDocumentLeader(t, f, goal, func(submit documentDelegation) { late = submit })
	if err = late(sources[0].ID, 1, forbiddenFormatter(t)); err == nil {
		t.Fatal("late callback outlived its executor")
	}
	for _, id := range []string{unselected.ID, "", sources[0].ID} {
		runDocumentLeader(t, f, goal, func(submit documentDelegation) {
			revision := int64(1)
			if id == sources[0].ID {
				revision++
			}
			if err := submit(id, revision, forbiddenFormatter(t)); err == nil {
				t.Fatal("wrong requirement or revision reached formatter")
			}
		})
	}
	for _, r := range []domain.PlanningRun{
		{ID: "consult", Generation: 1, Purpose: domain.ConsultationPurpose},
		{ID: "scope", Generation: 1, ScopeRequestID: "scope"},
		{ID: "change", Generation: 1, RequirementChangeID: "change"},
		{ID: "recovery", Generation: 1, FailureAssessmentID: "failed"},
	} {
		if withDocumentDelegation(ctx, f.s, r).Value(documentDelegationKey{}) != nil {
			t.Fatal("non-evaluation received a delegation")
		}
	}
	if len(readDocuments(t, f).Proposals) != 0 {
		t.Fatal("unexpected write")
	}
}

func TestDocumentDelegationRechecksOnDelivery(t *testing.T) {
	for _, change := range []string{"expiry", "epoch", "source", "input", "attempt", "generation", "baseline"} {
		t.Run(change, func(t *testing.T) {
			f, goal, sources := documentProject(t)
			ctx := t.Context()
			source := sources[0]
			scheduleTest(t, f, goal, "prepare")
			worker := PlanningWorker{Service: f.s}
			r, _, _, err := worker.reserve(ctx)
			if err != nil || r.State != "running" {
				t.Fatalf("reserve: %v", err)
			}
			submit := withDocumentDelegation(ctx, f.s, r).Value(documentDelegationKey{}).(documentDelegation)
			called := false
			err = submit(source.ID, 1, func(raw []byte) (documentDraft, error) {
				called = true
				draft := documentDraft{InputDigest: Hash(string(raw)), Title: "title", Body: "text", Reason: "why", Impact: "impact"}
				switch change {
				case "expiry":
					f.now = f.now.Add(time.Hour)
				case "input":
					draft.InputDigest = Hash("other")
				case "epoch":
					if err := f.s.DB.Update(ctx, store.RenewCoordinationEpoch); err != nil {
						t.Fatal(err)
					}
				case "source":
					reviseDocumentRequirement(t, f, source)
				default:
					err := f.s.DB.Update(ctx, func(tx *store.Tx) error {
						runs, err := store.List[domain.PlanningRun](tx, "planning_run")
						if err != nil {
							return err
						}
						live := runs[len(runs)-1]
						switch change {
						case "attempt":
							live.Attempt++
						case "generation":
							live.Generation++
						case "baseline":
							live.BaselineDigest = Hash("other")
						}
						return tx.Put("planning_run", live.ID, live)
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				return draft, nil
			})
			if !called || err == nil {
				t.Fatal("changed delegation was not refused at delivery")
			}
			if len(readDocuments(t, f).Proposals) != 0 {
				t.Fatal("stale draft persisted")
			}
		})
	}
}

func reviseDocumentRequirement(t *testing.T, f *serviceFixture, source domain.Requirement) {
	t.Helper()
	_, err := f.s.EditRequirement(t.Context(), f.owner, "revise-doc", source.ID, "revise",
		domain.RequirementEdit{ExpectedVersion: source.Version, Title: source.Title, Body: "New text", Reason: "Policy changed"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDocumentReviewRejectsChangedOriginOrDecision(t *testing.T) {
	f, goal, sources := documentProject(t)
	p := proposeSupplement(t, f, goal, sources[0])
	reviews := DocumentReviews{f.s}
	ctx := t.Context()
	accept := documentRequest(p, "accept")
	if _, err := reviews.Read(ctx, f.node); err == nil {
		t.Fatal("node read Owner material")
	}
	for _, change := range []func(*domain.DocumentProposalDecisionRequest){
		func(in *domain.DocumentProposalDecisionRequest) { in.ProjectID = "elsewhere" },
		func(in *domain.DocumentProposalDecisionRequest) { in.Digest = strings.Repeat("0", 64) },
		func(in *domain.DocumentProposalDecisionRequest) { in.ExpectedVersion++ },
		func(in *domain.DocumentProposalDecisionRequest) { in.Action = "publish" },
	} {
		in := accept
		change(&in)
		if _, err := reviews.Decide(ctx, f.owner, ID("bad_"), in); err == nil {
			t.Fatal("decision drift accepted")
		}
	}
	other, _, _ := documentProject(t)
	if _, err := (DocumentReviews{other.s}).Decide(ctx, other.owner, "copied", accept); err == nil {
		t.Fatal("decision crossed independent stores with the same project ID")
	}
	newer := proposeSupplement(t, f, goal, sources[0])
	if _, err := reviews.Decide(ctx, f.owner, "old", accept); err == nil {
		t.Fatal("superseded proposal accepted")
	}
	reviseDocumentRequirement(t, f, sources[0])
	if _, err := reviews.Decide(ctx, f.owner, "changed", documentRequest(newer, "accept")); err == nil {
		t.Fatal("changed source accepted")
	}
	docs := readDocuments(t, f)
	if docs.DocumentVersion != 0 || docs.Proposals[0].Current || docs.Proposals[1].Current {
		t.Fatal("expected only stale proposals")
	}
}

func TestDocumentReviewConcurrentDecisions(t *testing.T) {
	f, goal, sources := documentProject(t)
	p := proposeSupplement(t, f, goal, sources[0])
	before := f.snapshot(t)
	errs := make(chan error, 2)
	for _, action := range []string{"accept", "return"} {
		go func() {
			_, err := (DocumentReviews{f.s}).Decide(t.Context(), f.owner, action, documentRequest(p, action))
			errs <- err
		}()
	}
	if first, second := <-errs, <-errs; (first == nil) == (second == nil) {
		t.Fatalf("need one winner: %v %v", first, second)
	}
	docs := readDocuments(t, f)
	if docs.Proposals[0].Version != 2 || docs.Proposals[0].Decision.DocumentVersion != docs.DocumentVersion ||
		len(f.snapshot(t).Events) != len(before.Events)+1 {
		t.Fatal("multiple decisions recorded")
	}
}

func TestDocumentReviewRechecksApprovedContext(t *testing.T) {
	for _, change := range []string{"withdraw", "epoch", "goal", "baseline"} {
		t.Run(change, func(t *testing.T) {
			f, goal, sources := documentProject(t)
			p := proposeSupplement(t, f, goal, sources[0])
			ctx := t.Context()
			var err error
			switch change {
			case "withdraw":
				_, err = f.s.EditRequirement(ctx, f.owner, "withdraw", p.Source.ID, "withdraw",
					domain.RequirementEdit{ExpectedVersion: sources[0].Version, Reason: "No longer applicable"})
			case "epoch":
				err = f.s.DB.Update(ctx, store.RenewCoordinationEpoch)
			case "goal":
				goal.Objective = "Changed goal"
				_, err = f.s.SavePlanning(ctx, f.owner, "changed-goal", domain.PlanningSaveRequest{ExpectedVersion: goal.Version, Document: goal})
			case "baseline":
				err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
					b, err := initialization(tx)
					if err != nil {
						return err
					}
					b.Version++
					b.ApprovedVersion = b.Version
					b.Result.InitializationVersion = b.Version
					b.Digest = initializationDigest(b)
					b.ApprovedDigest = b.Digest
					return tx.Put("initialization", "current", b)
				})
			}
			if err != nil {
				t.Fatal(err)
			}
			before := f.s.DB.Changes()
			if _, err = (DocumentReviews{f.s}).Decide(ctx, f.owner, "late", documentRequest(p, "accept")); err == nil {
				t.Fatal("old proposal accepted")
			}
			docs := readDocuments(t, f)
			if docs.DocumentVersion != 0 || len(docs.Proposals) != 1 || docs.Proposals[0].Current || docs.Proposals[0].Decision != nil {
				t.Fatal("stale proposal lost history or advanced the document")
			}
			select {
			case <-before:
				t.Fatal("stale acceptance produced a write")
			default:
			}
		})
	}
}
