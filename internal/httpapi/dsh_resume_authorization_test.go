package httpapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

type dshResumeHTTP struct {
	dshCorrectionFixture
	runnerPath, ownerPath string
	evidence              domain.DSHResumeEvidence
}

func newDSHResumeHTTP(f dshCorrectionFixture) dshResumeHTTP {
	return dshResumeHTTP{dshCorrectionFixture: f,
		runnerPath: "/api/v1/runs/" + f.run.ID + "/dsh-resume-",
		ownerPath:  "/api/v1/dsh-resume-authorizations/" + f.run.ID,
		evidence: domain.DSHResumeEvidence{LinkRevision: 1, Scope: f.initial,
			NativeSessionDigest: f.report.NativeSessionDigest, LocalProofDigest: app.Hash("fixture-local-proof")}}
}

func checkDSHResumeHTTP(t *testing.T, handler http.Handler, method, path, token, key string, value any, want int) domain.DSHResumeAuthorization {
	t.Helper()
	w := serveDSHCorrectionHTTP(handler, method, path, token, key, value)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	var record domain.DSHResumeAuthorization
	if want == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
	}
	return record
}

func (f dshResumeHTTP) reportEvidence(t *testing.T) domain.DSHResumeAuthorization {
	t.Helper()
	return checkDSHResumeHTTP(t, f.server.RunnerHandler(), "POST", f.runnerPath+"evidence", f.node.Token, "evidence", f.evidence, 200)
}

func TestDSHResumeAuthorizationScopedClaimIsSingleUse(t *testing.T) {
	f := newDSHResumeHTTP(newDSHCorrectionFixture(t))
	runner, admin := f.server.RunnerHandler(), f.server.AdminHandler()
	other := f.register(t, "Another paired Runner")
	before, err := f.server.Service.Snapshot(t.Context(), f.ownerActor)
	if err != nil {
		t.Fatal(err)
	}
	authorize := f.ownerPath + "/authorize"
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "pending-link", domain.DSHResumeDecision{}, 404)
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"evidence", f.owner, "owner-report", f.evidence, 403)
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"evidence", other.Token, "other-report", f.evidence, 404)
	for key, edit := range map[string]func(*domain.DSHResumeEvidence){
		"wrong-binding":    func(e *domain.DSHResumeEvidence) { e.Scope.BindingID = f.report.Scope.BindingID },
		"wrong-generation": func(e *domain.DSHResumeEvidence) { e.Scope.BindingGeneration++ },
		"wrong-session":    func(e *domain.DSHResumeEvidence) { e.NativeSessionDigest = app.Hash("other-session") },
	} {
		changed := f.evidence
		edit(&changed)
		want := 409
		if key == "wrong-generation" {
			want = 400
		}
		checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"evidence", f.node.Token, key, changed, want)
	}
	verified := f.reportEvidence(t)
	if verified.ID == "" || verified.TaskID != f.task.ID || verified.State != domain.DSHResumeEvidenceVerified || verified.Evidence != f.evidence {
		t.Fatalf("incorrect verified identity: %+v", verified)
	}
	if repeated := f.reportEvidence(t); repeated != verified {
		t.Fatal("exact report changed evidence")
	}
	checkDSHResumeHTTP(t, runner, "GET", f.runnerPath+"authorization", other.Token, "", nil, 404)
	claim := domain.DSHResumeClaim{AuthorizationID: verified.ID, Evidence: f.evidence}
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "before-owner", claim, 409)
	decision := domain.DSHResumeDecision{EvidenceID: verified.ID, ExpectedLinkRevision: 1}
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.node.Token, "node-authorize", decision, 403)
	wrongRevision := decision
	wrongRevision.ExpectedLinkRevision++
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "wrong-revision", wrongRevision, 409)
	want := verified
	want.State = domain.DSHResumeAuthorized
	if got := checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "authorize", decision, 200); got != want {
		t.Fatalf("Owner authorized different evidence: %+v", got)
	}
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", other.Token, "other-claim", claim, 404)
	wrongProof := claim
	wrongProof.Evidence.LocalProofDigest = app.Hash("changed-local-proof")
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "changed-proof", wrongProof, 409)
	checkDSHCorrectionHTTP(t, runner, "POST", "/api/v1/runs/"+f.run.ID+"/dsh-binding-link-correction",
		f.node.Token, "after-authorize", f.report, 409)

	// Race with the same idempotency key: the result can be read, never reclaimed.
	start := make(chan struct{})
	results := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			results <- serveDSHCorrectionHTTP(runner, "POST", f.runnerPath+"claim", f.node.Token, "resume-claim", claim).Code
		}()
	}
	close(start)
	counts := map[int]int{}
	counts[<-results]++
	counts[<-results]++
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatalf("expected one claim and one conflict, got %v", counts)
	}
	checkDSHResumeHTTP(t, admin, "POST", authorize, f.owner, "authorize", decision, 409)
	db, err := store.Open(filepath.Join(f.server.Service.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cold := &Server{Service: app.New(db, f.server.Service.Dir)}
	want.State = domain.DSHResumeClaimed
	if got := checkDSHResumeHTTP(t, cold.AdminHandler(), "GET", f.ownerPath, f.owner, "", nil, 200); got != want {
		t.Fatalf("claim did not persist: %+v", got)
	}
	checkDSHResumeHTTP(t, cold.RunnerHandler(), "POST", f.runnerPath+"claim", f.node.Token, "resume-claim", claim, 409)
	after, err := cold.Service.Snapshot(t.Context(), f.ownerActor)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"dsh.resume_evidence_verified", "dsh.resume_authorized", "dsh.resume_claim_recorded"} {
		count := 0
		for _, event := range after.Events {
			if event.Kind == kind && event.ObjectID == f.run.ID && event.Detail == want.ID {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("got %d audit entries for %s", count, kind)
		}
	}
	before.Events, after.Events = nil, nil
	if !reflect.DeepEqual(before, after) {
		t.Fatal("resume authorization changed task, execution, budget, policy or candidate state")
	}
}

func TestDSHResumeAuthorizationRejectsSupersededEvidence(t *testing.T) {
	f := newDSHResumeHTTP(newDSHCorrectionFixture(t))
	verified := f.reportEvidence(t)
	runner, admin := f.server.RunnerHandler(), f.server.AdminHandler()
	staged := checkDSHCorrectionHTTP(t, runner, "POST", "/api/v1/runs/"+f.run.ID+"/dsh-binding-link-correction", f.node.Token, "stage", f.report, 200)
	decision := domain.DSHResumeDecision{EvidenceID: verified.ID, ExpectedLinkRevision: 1}
	checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "while-correcting", decision, 409)
	confirmed := checkDSHCorrectionHTTP(t, admin, "POST", "/api/v1/dsh-binding-links/"+f.run.ID+"/confirm-correction",
		f.owner, "confirm", domain.DSHBindingLinkCorrectionConfirm{ExpectedRevision: 1, CorrectionID: staged.Correction.ID}, 200)
	checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "superseded", decision, 409)
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"evidence", f.node.Token, "evidence", f.evidence, 409)
	f.evidence.LinkRevision, f.evidence.Scope = confirmed.Revision, confirmed.Scope
	fresh := checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"evidence", f.node.Token, "current", f.evidence, 200)
	if fresh.ID == "" || fresh.ID == verified.ID || fresh.Evidence != f.evidence {
		t.Fatalf("superseding report reused stale evidence: %+v", fresh)
	}
	checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "old-decision", decision, 409)
}

func TestDSHResumeAuthorizationRevalidatesAssignmentAfterDecision(t *testing.T) {
	for _, change := range []string{"revoked", "reassigned"} {
		t.Run(change, func(t *testing.T) {
			f := newDSHResumeHTTP(newDSHCorrectionFixture(t))
			verified := f.reportEvidence(t)
			admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
			decision := domain.DSHResumeDecision{EvidenceID: verified.ID, ExpectedLinkRevision: 1}
			claim := domain.DSHResumeClaim{AuthorizationID: verified.ID, Evidence: f.evidence}
			checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "authorize", decision, 200)
			if change == "revoked" {
				checkDSHCorrectionHTTP(t, admin, "POST", "/api/v1/nodes/"+f.run.NodeID+"/revoke", f.owner, "revoke", nil, 200)
				checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "resume-claim", claim, 401)
				checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "authorize", decision, 403)
				return
			}
			s := f.server.Service
			other := f.register(t, "Replacement Runner")
			actor, err := s.Authenticate(t.Context(), other.Token)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.TaskAction(t.Context(), f.ownerActor, "resume", f.task.ID, "resume",
				domain.VersionRequest{ExpectedVersion: f.task.Version}); err != nil {
				t.Fatal(err)
			}
			raw, err := s.Claim(t.Context(), actor, "replacement", dshLinkClaim(), strings.Repeat("a", 40))
			var replacement domain.Assignment
			if err != nil || json.Unmarshal(raw, &replacement) != nil || replacement.Run.NodeID != actor.NodeID ||
				replacement.Run.Generation != f.run.Generation+1 {
				t.Fatalf("replacement fixture did not assign a later generation: %s %v", raw, err)
			}
			checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "resume-claim", claim, 409)
			checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", other.Token, "claim", claim, 404)
			checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "authorize", decision, 409)
		})
	}
}

func TestDSHResumeAuthorizationRequiresCenterSessionReceipt(t *testing.T) {
	f := newDSHResumeHTTP(newDSHCorrectionFixtureWithSession(t, ""))
	response := serveDSHCorrectionHTTP(f.server.RunnerHandler(), "POST", f.runnerPath+"evidence", f.node.Token, "missing-receipt", f.evidence)
	if response.Code != 409 || !strings.Contains(response.Body.String(), "Center 缺少原生会话交接回执") {
		t.Fatalf("expected a visible missing-receipt conflict, got %d %s", response.Code, response.Body.String())
	}
	if !f.run.Quiescent || f.run.SessionID != "" {
		t.Fatal("fixture must settle a stopped Run without a Center SessionID")
	}
	checkDSHResumeHTTP(t, f.server.AdminHandler(), "POST", f.ownerPath+"/authorize", f.owner, "authorize", domain.DSHResumeDecision{}, 409)
}
