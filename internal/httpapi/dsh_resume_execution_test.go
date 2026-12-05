package httpapi

import (
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestDSHResumeExecutionFencesReplacementUntilSettled(t *testing.T) {
	for _, final := range []string{domain.DSHResumeConfirmed, domain.DSHResumeNotSent, domain.DSHResumeUnknown} {
		t.Run(final, func(t *testing.T) {
			f := newDSHResumeHTTP(newDSHCorrectionFixture(t))
			verified := f.reportEvidence(t)
			admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
			decision := domain.DSHResumeDecision{EvidenceID: verified.ID, ExpectedLinkRevision: 1}
			checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "authorize", decision, 200)
			other := f.register(t, "Foreign Runner")
			claim := domain.DSHResumeClaim{AuthorizationID: verified.ID, Evidence: f.evidence, Execute: true}
			checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", other.Token, "resume-execution", claim, 404)
			claimed := checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "resume-execution", claim, 200)
			if claimed.ID != verified.ID || claimed.State != domain.DSHResumeDispatchPending {
				t.Fatalf("execution did not claim original scope: %+v", claimed)
			}
			checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "resume-execution", claim, 409)
			replacement := "/api/v1/tasks/" + f.task.ID + "/resume"
			version := domain.VersionRequest{ExpectedVersion: f.task.Version}
			checkDSHResumeHTTP(t, admin, "POST", replacement, f.owner, "replace-while-pending", version, 409)

			db, err := store.Open(filepath.Join(f.server.Service.Dir, "coordica.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			cold := &Server{Service: app.New(db, f.server.Service.Dir)}
			admin, runner = cold.AdminHandler(), cold.RunnerHandler()
			if got := checkDSHResumeHTTP(t, admin, "GET", f.ownerPath, f.owner, "", nil, 200); got != claimed {
				t.Fatal("execution claim changed on database reopen")
			}
			checkDSHResumeHTTP(t, admin, "POST", replacement, f.owner, "replace-after-reopen", version, 409)
			result := domain.DSHResumeResult{State: final, CommandID: "command_" + strings.Repeat("a", 32)}
			if final == domain.DSHResumeConfirmed {
				result.ReleaseID = "command_" + strings.Repeat("b", 32)
			}
			settlement := domain.DSHResumeSettlement{AuthorizationID: verified.ID, Result: result}
			checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", other.Token, "foreign-result", settlement, 404)
			wrong := settlement
			wrong.AuthorizationID = "different-original-authorization"
			checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", f.node.Token, "different-result", wrong, 409)
			settled := checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", f.node.Token, "result", settlement, 200)
			if settled.Result != result || settled.State != final || settled.Evidence != verified.Evidence {
				t.Fatalf("settlement changed scope or receipt: %+v", settled)
			}
			if got := checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", f.node.Token, "result", settlement, 200); got != settled {
				t.Fatal("reporting the exact observation twice changed it")
			}
			checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "resume-execution", claim, 409)
			if final == domain.DSHResumeUnknown {
				checkDSHResumeHTTP(t, admin, "POST", replacement, f.owner, "replace-after-result", version, 409)
				wrong = domain.DSHResumeSettlement{AuthorizationID: verified.ID, Result: domain.DSHResumeResult{State: domain.DSHResumeNotSent}}
				checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", f.node.Token, "rewrite-result", wrong, 409)
			} else {
				checkDSHResumeHTTP(t, admin, "POST", replacement, f.owner, "replace-after-result", version, 200)
			}
		})
	}
}

func TestDSHResumeExecutionCannotPromoteRecordedClaim(t *testing.T) {
	f := newDSHResumeHTTP(newDSHCorrectionFixture(t))
	verified := f.reportEvidence(t)
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	decision := domain.DSHResumeDecision{EvidenceID: verified.ID, ExpectedLinkRevision: 1}
	checkDSHResumeHTTP(t, admin, "POST", f.ownerPath+"/authorize", f.owner, "authorize", decision, 200)
	claim := domain.DSHResumeClaim{AuthorizationID: verified.ID, Evidence: f.evidence}
	recorded := checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "record-only", claim, 200)
	if recorded.State != domain.DSHResumeClaimed {
		t.Fatalf("record-only claim changed execution state: %+v", recorded)
	}
	claim.Execute = true
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"claim", f.node.Token, "promote", claim, 409)
	settlement := domain.DSHResumeSettlement{AuthorizationID: verified.ID, Result: domain.DSHResumeResult{State: domain.DSHResumeNotSent}}
	checkDSHResumeHTTP(t, runner, "POST", f.runnerPath+"result", f.node.Token, "settle-record-only", settlement, 409)
}
