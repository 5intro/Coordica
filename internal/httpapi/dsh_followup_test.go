package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func followupFixture(t *testing.T) (dshResumeHTTP, domain.DSHFollowupDecision) {
	t.Helper()
	f := newDSHResumeHTTP(newDSHCorrectionFixture(t))
	verified := f.reportEvidence(t)
	presence := dshLinkClaim()
	presence.Capabilities[0].DSHWorkbenchResume = true
	if w := serveDSHCorrectionHTTP(f.server.RunnerHandler(), "POST", "/api/v1/runner/presence", f.node.Token, "", presence); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	checkDSHResumeHTTP(t, f.server.AdminHandler(), "POST", f.ownerPath+"/authorize", f.owner, "resume-only", domain.DSHResumeDecision{
		EvidenceID: verified.ID, ExpectedLinkRevision: 1}, 200)
	const input = "第二问 A\n  "
	return f, domain.DSHFollowupDecision{EvidenceID: verified.ID, ExpectedLinkRevision: 1, Input: input, InputSHA256: app.Hash(input)}
}

func TestDSHFollowupConsumesOnlyOneExactInputAcrossRestart(t *testing.T) {
	f, decision := followupFixture(t)
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	claimPath := "/api/v1/runs/" + f.run.ID + "/dsh-followup-claim"
	authorize := f.ownerPath + "/authorize-followup"
	claim := domain.DSHFollowupClaim{Evidence: f.evidence, InputSHA256: decision.InputSHA256}
	checkDSHResumeHTTP(t, runner, "POST", claimPath, f.node.Token, "only-resume", claim, 409)
	changed := decision
	changed.Input += "B"
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "changed-input", changed, 400)
	changed.InputSHA256 = app.Hash(changed.Input)
	wrong := decision
	wrong.ExpectedLinkRevision++
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "wrong-revision", wrong, 409)
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.node.Token, "only-owner", decision, 403)
	authorized := checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "confirm", decision, 200)
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "changed-confirmation", changed, 409)
	if authorized.Followup.ID == "" || authorized.Followup.InputSHA256 != app.Hash(decision.Input) || authorized.Evidence != f.evidence {
		t.Fatal("wrong confirmed input or scope")
	}
	claim.ConfirmationID = authorized.Followup.ID
	other := f.register(t, "Other fixture node")
	checkDSHResumeHTTP(t, runner, "POST", claimPath, other.Token, "other", claim, 404)
	mismatch := claim
	mismatch.Evidence.Scope.BindingGeneration++
	checkDSHResumeHTTP(t, runner, "POST", claimPath, f.node.Token, "generation", mismatch, 409)
	mismatch = claim
	mismatch.InputSHA256 = changed.InputSHA256
	checkDSHResumeHTTP(t, runner, "POST", claimPath, f.node.Token, "different-input", mismatch, 409)
	// Two simultaneous claims race for the same receipt. Plaintext only
	// travels in the one successful claim response, never in a later read.
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, key := range []string{"claim-1", "claim-2"} {
		go func() {
			<-start
			responses <- serveDSHCorrectionHTTP(runner, "POST", claimPath, f.node.Token, key, claim)
		}()
	}
	close(start)
	winners := 0
	for range 2 {
		w := <-responses
		if w.Code == 409 {
			continue
		}
		var delivery domain.DSHFollowupDelivery
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &delivery) != nil || delivery.Input != decision.Input ||
			delivery.Authorization.Followup.State != domain.DSHFollowupClaimed || delivery.Authorization.Evidence != f.evidence {
			t.Fatalf("bad delivery: %d %s", w.Code, w.Body.String())
		}
		winners++
	}
	if winners != 1 {
		t.Fatalf("won %d claims", winners)
	}
	db, err := store.Open(filepath.Join(f.server.Service.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cold := &Server{Service: app.New(db, f.server.Service.Dir)}
	for _, key := range []string{"claim-1", "claim-2", "new-key"} {
		checkDSHResumeHTTP(t, cold.RunnerHandler(), "POST", claimPath, f.node.Token, key, claim, 409)
	}
	record := checkDSHResumeHTTP(t, cold.AdminHandler(), "GET", f.ownerPath, f.owner, "", nil, 200)
	if record.Followup.State != domain.DSHFollowupClaimed || record.Followup.ID != claim.ConfirmationID || record.State != domain.DSHResumeAuthorized {
		t.Fatal("cold receipt changed")
	}
	before := serveDSHCorrectionHTTP(cold.AdminHandler(), "GET", f.ownerPath, f.owner, "", nil)
	if strings.Contains(before.Body.String(), "第二问 A") {
		t.Fatal("receipt disclosed the private input")
	}
	snapshot, err := cold.Service.Snapshot(t.Context(), f.ownerActor)
	if err != nil || len(snapshot.Runs) != 1 || len(snapshot.Tasks) != 1 || len(snapshot.Candidates) != 0 {
		t.Fatal("input handoff changed execution")
	}
}

func TestDSHFollowupRejectsRevokedExpiredOrUnavailableScope(t *testing.T) {
	for _, reason := range []string{"owner-revoked", "node-revoked", "pilot-off", "resume-unknown", "resource-held", "task-version", "other-pilot-unknown"} {
		t.Run(reason, func(t *testing.T) {
			f, in := followupFixture(t)
			admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
			record := checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize-followup", f.owner, "authorize-input", in, 200)
			claim := domain.DSHFollowupClaim{Evidence: f.evidence, InputSHA256: in.InputSHA256, ConfirmationID: record.Followup.ID}
			want := 409
			switch reason {
			case "owner-revoked":
				ref := domain.DSHFollowupReference{ConfirmationID: record.Followup.ID, InputSHA256: in.InputSHA256}
				got := checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/revoke-followup", f.owner, "revoke", ref, 200)
				if got.Followup.State != domain.DSHFollowupRevoked {
					t.Fatal("not revoked")
				}
			case "node-revoked":
				checkDSHCorrectionHTTP(t, admin, "POST", "/api/v1/nodes/"+f.run.NodeID+"/revoke", f.owner, "revoke-node", nil, 200)
				want = 401
				ref := domain.DSHFollowupReference{ConfirmationID: record.Followup.ID, InputSHA256: in.InputSHA256}
				checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/revoke-followup", f.owner, "withdraw-after-node-revoked", ref, 200)
			case "pilot-off":
				if w := serveDSHCorrectionHTTP(runner, "POST", "/api/v1/runner/presence", f.node.Token, "", dshLinkClaim()); w.Code != 200 {
					t.Fatal(w.Body.String())
				}
			case "resume-unknown":
				consumed := checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "resume-request", domain.DSHResumeClaim{AuthorizationID: record.ID, Evidence: f.evidence, Execute: true}, 200)
				if consumed.Followup.State != domain.DSHFollowupExpired {
					t.Fatal("pending input survived a resume")
				}
				checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", f.node.Token, "lost-resume", domain.DSHResumeSettlement{AuthorizationID: record.ID, Result: domain.DSHResumeResult{State: domain.DSHResumeUnknown}}, 200)
			case "task-version":
				_, err := f.server.Service.TaskBudget(t.Context(), f.ownerActor, "update-task-budget", f.task.ID,
					domain.BudgetRequest{ExpectedVersion: f.task.Version, BudgetSeconds: &f.task.BudgetSeconds, Reason: "reconfirm fixture limits"})
				if err != nil {
					t.Fatal(err)
				}
			case "other-pilot-unknown":
				other := record
				other.ID = "other-pilot"
				other.Evidence.Scope.RunID = "other-run"
				other.State = domain.DSHResumeUnknown
				if err := f.server.Service.DB.Update(t.Context(), func(tx *store.Tx) error {
					return tx.Put("dsh_resume_authorization", other.Evidence.Scope.RunID, other)
				}); err != nil {
					t.Fatal(err)
				}
			case "resource-held":
				// The resource changes owner without modifying the approved task.
				err := f.server.Service.DB.Update(t.Context(), func(tx *store.Tx) error {
					id := f.task.HotResources[0]
					return tx.Put("resource", id, domain.Resource{ID: id, TaskID: "another-task"})
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			checkDSHResumeHTTP(t, runner, "POST", "/api/v1/runs/"+f.run.ID+"/dsh-followup-claim", f.node.Token, "claim-after-change", claim, want)
		})
	}
}
