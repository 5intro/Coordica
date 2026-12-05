package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestDSHWorkbenchQueuesExactAuthorizationForOriginalOptedInRunner(t *testing.T) {
	f := newDSHResumeHTTP(newDSHCorrectionFixture(t))
	verified := f.reportEvidence(t)
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	decision := domain.DSHResumeDecision{EvidenceID: verified.ID, ExpectedLinkRevision: verified.Evidence.LinkRevision}
	request := f.ownerPath + "/request-execution"
	checkDSHResumeHTTP(t, admin, "POST", request, f.owner, "no-owner-authorization", decision, 409)
	checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "authorize", decision, 200)
	checkDSHResumeHTTP(t, admin, "POST", request, f.owner, "default-off", decision, 409)
	other := f.register(t, "Other opted-in Runner")
	presence := dshLinkClaim()
	presence.Capabilities[0].DSHWorkbenchResume = true
	for _, credential := range []string{f.node.Token, other.Token} {
		w := serveDSHCorrectionHTTP(runner, "POST", "/api/v1/runner/presence", credential, "", presence)
		if w.Code != 200 {
			t.Fatalf("presence rejected: %d %s", w.Code, w.Body.String())
		}
	}
	checkDSHResumeHTTP(t, admin, "POST", request, f.node.Token, "runner-is-not-owner", decision, 403)
	old := decision
	old.ExpectedLinkRevision++
	checkDSHResumeHTTP(t, admin, "POST", request, f.owner, "different-version", old, 409)
	queued := checkDSHResumeHTTP(t, admin, "POST", request, f.owner, "request", decision, 200)
	if queued.State != domain.DSHResumeRequested || !queued.Workbench || queued.ID != verified.ID || queued.Evidence != verified.Evidence {
		t.Fatalf("request changed the original authorization: %+v", queued)
	}
	if repeated := checkDSHResumeHTTP(t, admin, "POST", request, f.owner, "request", decision, 200); repeated != queued {
		t.Fatal("exact retry changed queue record")
	}

	db, err := store.Open(filepath.Join(f.server.Service.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cold := &Server{Service: app.New(db, f.server.Service.Dir)}
	admin, runner = cold.AdminHandler(), cold.RunnerHandler()
	next := "/api/v1/runner/dsh-resume-request"
	empty := func(handler http.Handler, credential string) *httptest.ResponseRecorder {
		return serveDSHCorrectionHTTP(handler, "GET", next, credential, "", nil)
	}
	if w := empty(runner, other.Token); w.Code != 200 || w.Body.String() != "null\n" {
		t.Fatalf("other node saw a request: %d %s", w.Code, w.Body.String())
	}
	for range 2 {
		if got := checkDSHResumeHTTP(t, runner, "GET", next, f.node.Token, "", nil, 200); got != queued {
			t.Fatalf("read took claim or returned a different record: %+v", got)
		}
	}
	claim := domain.DSHResumeClaim{AuthorizationID: queued.ID, Evidence: queued.Evidence, Execute: true}
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "cli-claim", claim, 409)
	claim.Workbench = true
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", other.Token, "foreign-claim", claim, 404)
	claimed := checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "claim-execute", claim, 200)
	if claimed.State != domain.DSHResumeDispatchPending || claimed.Evidence != queued.Evidence || claimed.ID != queued.ID {
		t.Fatalf("original node did not take the queued authorization: %+v", claimed)
	}
	checkDSHResumeHTTP(t, admin, "POST", request, f.owner, "request", decision, 409)
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "claim-execute", claim, 409)
	if w := empty(runner, f.node.Token); w.Code != 200 || w.Body.String() != "null\n" {
		t.Fatalf("consumed authorization returned after reconnect: %d %s", w.Code, w.Body.String())
	}
	presence.Capabilities[0].DSHWorkbenchResume = false
	if w := serveDSHCorrectionHTTP(runner, "POST", "/api/v1/runner/presence", f.node.Token, "", presence); w.Code != 200 {
		t.Fatalf("disable presence: %d %s", w.Code, w.Body.String())
	}
	checkDSHResumeHTTP(t, runner, "GET", f.runnerPath+"authorization", f.node.Token, "", nil, 409)
	checkDSHResumeHTTP(t, admin, "GET", f.ownerPath, f.owner, "", nil, 200)
	result := domain.DSHResumeSettlement{AuthorizationID: queued.ID, Result: domain.DSHResumeResult{State: domain.DSHResumeNotSent}}
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", f.node.Token, "stop-before-send", result, 200)
}
