package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestDSHPreparationLeaseRequiresOriginalNodeAndCannotReplay(t *testing.T) {
	for _, scenario := range []string{"confirmed", "lost-delivery", "revoked", "expired", "resume-first", "legacy-input", "opt-out"} {
		t.Run(scenario, func(t *testing.T) {
			f, input := followupFixture(t)
			owner, runner := f.server.AdminHandler(), f.server.RunnerHandler()
			at := time.Now().UTC()
			f.server.Service.Now = func() time.Time { return at }
			input.PrepareOnly = true
			authorize := f.ownerPath + "/authorize-followup"
			checkDSHResumeHTTP(t, owner, "POST", authorize, f.owner, "legacy-node", input, 409)
			presence := dshLinkClaim()
			presence.Capabilities[0].DSHWorkbenchResume = true
			presence.Capabilities[0].DSHFollowupPreparation = true
			if w := serveDSHCorrectionHTTP(runner, "POST", "/api/v1/runner/presence", f.node.Token, "", presence); w.Code != 200 {
				t.Fatal(w.Body.String())
			}
			if scenario == "legacy-input" {
				legacy := input
				legacy.PrepareOnly = false
				checkDSHResumeHTTP(t, owner, "POST", authorize, f.owner, "handoff", legacy, 200)
				checkDSHResumeHTTP(t, owner, "POST", authorize, f.owner, "upgrade", input, 409)
				return
			}
			record := checkDSHResumeHTTP(t, owner, "POST", authorize, f.owner, "prepare", input, 200)
			lease := record.Followup
			if lease.State != domain.DSHFollowupPrepareRequested || lease.ExpiresAtMS != at.Add(time.Minute).UnixMilli() {
				t.Fatal(lease)
			}
			next := "/api/v1/runner/dsh-resume-request"
			poll := func(token string) string {
				t.Helper()
				w := serveDSHCorrectionHTTP(runner, "GET", next, token, "", nil)
				if w.Code != 200 {
					t.Fatal(w.Body.String())
				}
				return w.Body.String()
			}
			other := f.register(t, "other paired runner")
			if poll(other.Token) != "null\n" || poll(f.node.Token) == "null\n" {
				t.Fatal("incorrect queue visibility")
			}
			claim := domain.DSHFollowupClaim{Evidence: f.evidence, ConfirmationID: lease.ID, InputSHA256: lease.InputSHA256}
			path := "/api/v1/runs/" + f.run.ID + "/dsh-followup-claim"
			ack := "/api/v1/runs/" + f.run.ID + "/dsh-followup-prepared"
			checkDSHResumeHTTP(t, runner, "POST", path, f.node.Token, "old-client", claim, 409)
			claim.PrepareOnly = true
			checkDSHResumeHTTP(t, runner, "POST", path, other.Token, "wrong-node", claim, 404)
			checkDSHResumeHTTP(t, runner, "POST", ack, f.node.Token, "no-delivery", claim, 409)
			stale := claim
			stale.Evidence.Scope.BindingGeneration++
			checkDSHResumeHTTP(t, runner, "POST", path, f.node.Token, "stale", stale, 409)
			switch scenario {
			case "revoked":
				checkDSHResumeHTTP(t, owner, "POST", f.ownerPath+"/revoke-followup", f.owner, "revoke", domain.DSHFollowupReference{ConfirmationID: lease.ID, InputSHA256: lease.InputSHA256}, 200)
			case "opt-out":
				presence.Capabilities[0].DSHFollowupPreparation = false
				if w := serveDSHCorrectionHTTP(runner, "POST", "/api/v1/runner/presence", f.node.Token, "", presence); w.Code != 200 {
					t.Fatal(w.Body.String())
				}
			case "expired":
				at = time.UnixMilli(lease.ExpiresAtMS)
				checkDSHResumeHTTP(t, runner, "POST", path, f.node.Token, "deadline", claim, 409)
				if err := f.server.Service.Expire(t.Context()); err != nil {
					t.Fatal(err)
				}
				record = checkDSHResumeHTTP(t, owner, "GET", f.ownerPath, f.owner, "", nil, 200)
				if record.Followup.State != domain.DSHFollowupTimedOut {
					t.Fatal(record.Followup)
				}
			case "resume-first":
				checkDSHResumeHTTP(t, owner, "POST", f.ownerPath+"/request-execution", f.owner, "resume", domain.DSHResumeDecision{EvidenceID: record.ID, ExpectedLinkRevision: f.evidence.LinkRevision}, 200)
			default:
				raceDSHPreparationClaims(t, runner, f.node.Token, path, input.Input, claim)
				coldDB, err := store.Open(filepath.Join(f.server.Service.Dir, "coordica.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer coldDB.Close()
				cold := &Server{Service: app.New(coldDB, f.server.Service.Dir)}
				runner, owner = cold.RunnerHandler(), cold.AdminHandler()
				want := domain.DSHFollowupPrepareTaken
				if scenario == "confirmed" {
					checkDSHResumeHTTP(t, runner, "POST", ack, f.node.Token, "stale-ack", stale, 409)
					checkDSHResumeHTTP(t, runner, "POST", ack, f.node.Token, "ack", claim, 200)
					want = domain.DSHFollowupPrepared
				}
				if got := checkDSHResumeHTTP(t, owner, "GET", f.ownerPath, f.owner, "", nil, 200); got.Followup.State != want {
					t.Fatal(got)
				}
				if poll(f.node.Token) != "null\n" {
					t.Fatal("reoffered after restart")
				}
			}
			checkDSHResumeHTTP(t, runner, "POST", path, f.node.Token, "one", claim, 409)
		})
	}
}

func raceDSHPreparationClaims(t *testing.T, runner http.Handler, token, path, input string, claim domain.DSHFollowupClaim) {
	t.Helper()
	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, key := range []string{"one", "two"} {
		go func() { replies <- serveDSHCorrectionHTTP(runner, "POST", path, token, key, claim) }()
	}
	wins := 0
	for range 2 {
		w := <-replies
		if w.Code == 409 {
			continue
		}
		var d domain.DSHFollowupDelivery
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil || d.Input != input || d.Authorization.Followup.State != domain.DSHFollowupPrepareTaken {
			t.Fatal(w.Body.String())
		}
		wins++
	}
	if wins != 1 {
		t.Fatal("one-time delivery count", wins)
	}

}
