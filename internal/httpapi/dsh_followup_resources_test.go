package httpapi

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

type dshHoldFixture struct {
	dshResumeHTTP
	input    domain.DSHFollowupResourceRequest
	presence domain.ClaimRequest
	now      time.Time
}

func prepareDSHHold(t *testing.T) *dshHoldFixture {
	t.Helper()
	f, in := followupFixture(t)
	h := &dshHoldFixture{dshResumeHTTP: f, now: time.Now().UTC(), presence: dshLinkClaim()}
	h.server.Service.Now = func() time.Time { return h.now }
	h.presence.Capabilities[0].DSHWorkbenchResume = true
	h.presence.Capabilities[0].DSHFollowupPreparation = true
	runner, owner := h.server.RunnerHandler(), h.server.AdminHandler()
	if w := serveDSHCorrectionHTTP(runner, "POST", "/api/v1/runner/presence", h.node.Token, "", h.presence); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	in.PrepareOnly = true
	record := checkDSHResumeHTTP(t, owner, "POST", h.ownerPath+"/authorize-followup", h.owner, "prepare", in, 200)
	claim := domain.DSHFollowupClaim{PrepareOnly: true, Evidence: h.evidence, ConfirmationID: record.Followup.ID, InputSHA256: in.InputSHA256}
	h.input = domain.DSHFollowupResourceRequest{ConfirmationID: claim.ConfirmationID, InputSHA256: claim.InputSHA256, Seconds: 15}
	for _, suffix := range []string{"dsh-followup-claim", "dsh-followup-prepared"} {
		w := serveDSHCorrectionHTTP(runner, "POST", "/api/v1/runs/"+h.run.ID+"/"+suffix, h.node.Token, suffix, claim)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	return h
}

func (h *dshHoldFixture) post(t *testing.T, key string, in domain.DSHFollowupResourceRequest, want int) domain.DSHResumeAuthorization {
	t.Helper()
	return checkDSHResumeHTTP(t, h.server.AdminHandler(), "POST", h.ownerPath+"/reserve-followup", h.owner, key, in, want)
}

func (h *dshHoldFixture) verifyAccounts(t *testing.T, seconds int64) {
	t.Helper()
	var task domain.Task
	var project domain.Project
	if err := h.server.Service.DB.View(t.Context(), func(tx *store.Tx) error {
		if err := tx.Get("task", h.task.ID, &task); err != nil {
			return err
		}
		return tx.Get("project", "project", &project)
	}); err != nil {
		t.Fatal(err)
	}
	if task.ReservedSeconds != seconds || project.ReservedSeconds != seconds || task.UsedSeconds != h.task.UsedSeconds ||
		task.Version != h.task.Version || task.Generation != h.task.Generation || task.HoldReason != "human_decision" {
		t.Fatalf("resource accounting changed unrelated task facts: %+v, project reserved=%d", task, project.ReservedSeconds)
	}
}

func TestDSHSecondTurnReservationRacesAndReturnsOnlyItsOwnResources(t *testing.T) {
	h := prepareDSHHold(t)
	owner := h.server.AdminHandler()
	runner := h.server.RunnerHandler()
	checkDSHResumeHTTP(t, owner, "POST", h.ownerPath+"/reserve-followup", h.node.Token, "node-cannot-reserve", h.input, 403)
	bad := h.input
	bad.InputSHA256 = app.Hash("other input")
	h.post(t, "body", bad, 409)
	bad = h.input
	bad.Seconds = 61
	h.post(t, "large", bad, 400)
	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, key := range []string{"hold1", "hold2"} {
		go func() {
			replies <- serveDSHCorrectionHTTP(owner, "POST", h.ownerPath+"/reserve-followup", h.owner, key, h.input)
		}()
	}
	wins := 0
	var record domain.DSHResumeAuthorization
	for range 2 {
		w := <-replies
		if w.Code == 409 {
			continue
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &record) != nil {
			t.Fatal(w.Body.String())
		}
		wins++
	}
	hold := record.Followup.ResourceHold
	if wins != 1 || hold.Seconds != h.input.Seconds || hold.State != domain.DSHResourcesHeld || hold.ID == "" {
		t.Fatal(wins, hold)
	}
	h.verifyAccounts(t, hold.Seconds)
	direct := domain.DSHResumeClaim{AuthorizationID: record.ID, Evidence: h.evidence, Execute: true}
	checkDSHResumeHTTP(t, runner, "POST", h.runnerPath+"claim", h.node.Token, "old-cli", direct, 409)
	checkDSHResumeHTTP(t, owner, "POST", h.ownerPath+"/request-execution", h.owner, "resume", domain.DSHResumeDecision{EvidenceID: record.ID, ExpectedLinkRevision: 1}, 409)
	db, err := store.Open(filepath.Join(h.server.Service.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cold := &Server{Service: app.New(db, h.server.Service.Dir)}
	cold.Service.Now = h.server.Service.Now
	if got := checkDSHResumeHTTP(t, cold.AdminHandler(), "GET", h.ownerPath, h.owner, "", nil, 200); got != record {
		t.Fatal("cold reservation changed")
	}
	release := domain.DSHFollowupResourceRelease{ConfirmationID: h.input.ConfirmationID, HoldID: hold.ID}
	returned := checkDSHResumeHTTP(t, cold.AdminHandler(), "POST", h.ownerPath+"/release-followup", h.owner, "release", release, 200)
	if returned.Followup.ResourceHold.State != domain.DSHResourcesReleased {
		t.Fatal(returned)
	}
	checkDSHResumeHTTP(t, cold.AdminHandler(), "POST", h.ownerPath+"/release-followup", h.owner, "release", release, 409)
	h.post(t, "hold1", h.input, 409)
	h.verifyAccounts(t, 0)
	if err := db.View(t.Context(), func(tx *store.Tx) error {
		var old domain.Resource
		if err := tx.Get("resource", h.task.HotResources[0], &old); err != nil {
			return err
		}
		if old.TaskID != h.task.ID {
			return errors.New("lost original task lock")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDSHSecondTurnReservationHonorsBudgetConflictAndDeadline(t *testing.T) {
	for _, scenario := range []string{"budget", "exhausted", "hot", "expired-input", "expired-hold", "revoked-node", "uncertain", "paused"} {
		t.Run(scenario, func(t *testing.T) {
			h := prepareDSHHold(t)
			s := h.server.Service
			switch scenario {
			case "expired-input":
				h.now = h.now.Add(time.Minute)
				h.post(t, "expired", h.input, 409)
			case "budget", "exhausted", "hot":
				if err := s.DB.Update(t.Context(), func(tx *store.Tx) error {
					if scenario == "hot" {
						return tx.Put("resource", h.task.HotResources[0], domain.Resource{ID: h.task.HotResources[0], TaskID: "other-task"})
					}
					settings := domain.DefaultAutomationSettings()
					settings.EnforceTimeLimits = true
					if err := tx.Put("automation", "current", settings); err != nil {
						return err
					}
					task := h.task
					task.BudgetSeconds = task.UsedSeconds + 1
					if scenario == "exhausted" {
						task.BudgetSeconds = task.UsedSeconds
					}
					return tx.Put("task", task.ID, task)
				}); err != nil {
					t.Fatal(err)
				}
				h.post(t, "unavailable", h.input, 409)
			default:
				record := h.post(t, "take", h.input, 200)
				expected := domain.DSHResourcesExpired
				switch scenario {
				case "revoked-node":
					checkDSHCorrectionHTTP(t, h.server.AdminHandler(), "POST", "/api/v1/nodes/"+h.node.NodeID+"/revoke", h.owner, "revoke", nil, 200)
					expected = domain.DSHResourcesInvalidated
				case "paused":
					snapshot, err := s.Snapshot(t.Context(), h.ownerActor)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := s.ProjectAction(t.Context(), h.ownerActor, "pause", "pause", domain.VersionRequest{ExpectedVersion: snapshot.Project.Version}); err != nil {
						t.Fatal(err)
					}
					expected = domain.DSHResourcesInvalidated
				case "uncertain":
					// Fault injection: an incompatible future sender may have crossed the native fence.
					// Neither timeout nor Owner release is proof of an unused grant in this state.
					record.State = domain.DSHResumeUnknown
					if err := s.DB.Update(t.Context(), func(tx *store.Tx) error { return tx.Put("dsh_resume_authorization", h.run.ID, record) }); err != nil {
						t.Fatal(err)
					}
					ref := domain.DSHFollowupResourceRelease{ConfirmationID: h.input.ConfirmationID, HoldID: record.Followup.ResourceHold.ID}
					checkDSHResumeHTTP(t, h.server.AdminHandler(), "POST", h.ownerPath+"/release-followup", h.owner, "uncertain", ref, 409)
					h.now = h.now.Add(time.Minute)
					if err := s.ExpireDSHResourceHolds(t.Context()); err != nil {
						t.Fatal(err)
					}
					h.verifyAccounts(t, h.input.Seconds)
					return
				default:
					h.now = time.UnixMilli(record.Followup.ResourceHold.UntilMS)
				}
				for range 2 {
					if err := s.ExpireDSHResourceHolds(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.DB.View(t.Context(), func(tx *store.Tx) error { return tx.Get("dsh_resume_authorization", h.run.ID, &record) }); err != nil {
					t.Fatal(err)
				}
				if record.Followup.ResourceHold.State != expected {
					t.Fatal(record)
				}
			}
			h.verifyAccounts(t, 0)
		})
	}
}

// The original stop retained its own hot lock. Use a free resource here to
// exercise the independent reservation through ordinary Center claim.
func TestDSHSecondTurnReservationExcludesOrdinaryClaims(t *testing.T) {
	for _, conflict := range []string{"slot", "hot-resource"} {
		t.Run(conflict, func(t *testing.T) {
			h := prepareDSHHold(t)
			s := h.server.Service
			ctx := t.Context()
			if err := s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Delete("resource", h.task.HotResources[0]) }); err != nil {
				t.Fatal(err)
			}
			other := h.register(t, "other paired worker")
			task := domain.Task{Title: "Contending task", Description: "Fixture change", Acceptance: "Fixture check", AllowedPaths: []string{"src/**"}, Tool: "dsh", HotResources: h.task.HotResources, BudgetSeconds: 90, MaxRunSeconds: 45}
			if conflict == "slot" {
				task.HotResources = nil
			}
			raw, err := s.CreateTask(ctx, h.ownerActor, "other-task", task)
			if err != nil || json.Unmarshal(raw, &task) != nil {
				t.Fatal(err)
			}
			if _, err := s.TaskAction(ctx, h.ownerActor, "approve-other", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); err != nil {
				t.Fatal(err)
			}
			got := h.post(t, "take", h.input, 200)
			claim := func(token, key string) json.RawMessage {
				t.Helper()
				a, err := s.Authenticate(ctx, token)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := s.Claim(ctx, a, key, h.presence, strings.Repeat("a", 40))
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			if string(claim(h.node.Token, "original-contends")) != "null" {
				t.Fatal("original node spent its reserved slot")
			}
			if conflict == "hot-resource" && string(claim(other.Token, "shared-resource")) != "null" {
				t.Fatal("other node took the reserved resource")
			}
			h.verifyAccounts(t, 15)
			ref := domain.DSHFollowupResourceRelease{ConfirmationID: h.input.ConfirmationID, HoldID: got.Followup.ResourceHold.ID}
			checkDSHResumeHTTP(t, h.server.AdminHandler(), "POST", h.ownerPath+"/release-followup", h.owner, "release", ref, 200)
			var granted domain.Assignment
			if json.Unmarshal(claim(other.Token, "after-release"), &granted) != nil || granted.Task.ID != task.ID || granted.Run.NodeID != other.NodeID {
				t.Fatal(granted)
			}
		})
	}
}

func TestDSHSecondTurnReservationCompetesAtomicallyWithOrdinaryGrant(t *testing.T) {
	h := prepareDSHHold(t)
	s := h.server.Service
	ready := domain.Task{Title: "Parallel claim", Description: "Another fixture task", Acceptance: "Fixture check", AllowedPaths: []string{"src/**"}, Tool: "dsh", BudgetSeconds: 90, MaxRunSeconds: 45}
	raw, err := s.CreateTask(t.Context(), h.ownerActor, "parallel-task", ready)
	if err != nil || json.Unmarshal(raw, &ready) != nil {
		t.Fatal(err)
	}
	if _, err := s.TaskAction(t.Context(), h.ownerActor, "approve-parallel", ready.ID, "approve", domain.VersionRequest{ExpectedVersion: ready.Version}); err != nil {
		t.Fatal(err)
	}
	actor, err := s.Authenticate(t.Context(), h.node.Token)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	hold := make(chan *httptest.ResponseRecorder, 1)
	type response struct {
		raw json.RawMessage
		err error
	}
	grant := make(chan response, 1)
	go func() {
		<-start
		hold <- serveDSHCorrectionHTTP(h.server.AdminHandler(), "POST", h.ownerPath+"/reserve-followup", h.owner, "race-reserve", h.input)
	}()
	go func() {
		<-start
		raw, err := s.Claim(t.Context(), actor, "race-claim", h.presence, strings.Repeat("a", 40))
		grant <- response{raw, err}
	}()
	close(start)
	result, ordinary := <-hold, <-grant
	if ordinary.err != nil {
		t.Fatal(ordinary.err)
	}
	var assignment *domain.Assignment
	if err := json.Unmarshal(ordinary.raw, &assignment); err != nil {
		t.Fatal(err)
	}
	if assignment == nil && result.Code == 200 {
		h.verifyAccounts(t, h.input.Seconds)
		return
	}
	if assignment == nil || assignment.Task.ID != ready.ID || result.Code != 409 {
		t.Fatalf("incompatible admissions: %d %s", result.Code, ordinary.raw)
	}
	h.verifyAccounts(t, 0)
}
