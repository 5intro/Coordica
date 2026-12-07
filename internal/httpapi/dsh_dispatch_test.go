package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func dispatchFixture(t *testing.T) (*dshHoldFixture, domain.DSHDispatchDecision) {
	t.Helper()
	h := prepareDSHHold(t)
	h.input.Seconds = 45
	held := h.post(t, "reserve", h.input, 200)
	body := "第二问 A\n  "
	in := domain.DSHDispatchDecision{ConfirmationID: h.input.ConfirmationID, HoldID: held.Followup.ResourceHold.ID, InputSHA256: app.Hash(body), Input: body}
	checkDSHResumeHTTP(t, h.server.AdminHandler(), "POST", h.ownerPath+"/dispatch-followup", h.owner, "old-node", in, 409)
	h.presence.Capabilities[0].DSHFollowupExecution = true
	w := serveDSHCorrectionHTTP(h.server.RunnerHandler(), "POST", "/api/v1/runner/presence", h.node.Token, "", h.presence)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	return h, in
}

func TestDSHDispatchConsumesAndSettlesExactExecutionOnce(t *testing.T) {
	h, in := dispatchFixture(t)
	s := h.server.Service
	admin, runner := h.server.AdminHandler(), h.server.RunnerHandler()
	path := h.ownerPath + "/dispatch-followup"
	bad := in
	bad.Input = "different"
	bad.InputSHA256 = app.Hash(bad.Input)
	checkDSHResumeHTTP(t, admin, "POST", path, h.owner, "alternate", bad, 409)
	checkDSHResumeHTTP(t, runner, "POST", path, h.node.Token, "node", in, 404)
	record := checkDSHResumeHTTP(t, admin, "POST", path, h.owner, "send", in, 200)
	ref := record.DispatchClaim()
	if ref.TargetGeneration != 2 || ref.HoldID != in.HoldID {
		t.Fatal(ref)
	}
	route := "/api/v1/runs/" + h.run.ID + "/dsh-dispatch-"
	badRef := ref
	badRef.Evidence.Scope.NodeID = "different"
	checkDSHResumeHTTP(t, runner, "POST", route+"take", h.node.Token, "wrong-scope", badRef, 409)
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, key := range []string{"take-left", "take-right"} {
		go func() { responses <- serveDSHCorrectionHTTP(runner, "POST", route+"take", h.node.Token, key, ref) }()
	}
	winners := 0
	for range 2 {
		w := <-responses
		if w.Code == 409 {
			continue
		}
		var delivery domain.DSHFollowupDelivery
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &delivery) != nil || delivery.Input != in.Input || delivery.Authorization.Followup.Dispatch.State != domain.DSHDispatchTaken {
			t.Fatal(w.Code, w.Body.String())
		}
		winners++
	}
	if winners != 1 {
		t.Fatal(winners)
	}
	db, err := store.Open(filepath.Join(s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cold := &Server{Service: app.New(db, s.Dir)}
	cold.Service.Now = s.Now
	runner = cold.RunnerHandler()
	checkDSHResumeHTTP(t, runner, "POST", route+"take", h.node.Token, "take-left", ref, 409)
	command := domain.DSHDispatchCommand{Claim: ref, OpenCommandID: "command_" + strings.Repeat("1", 32)}
	checkDSHResumeHTTP(t, runner, "POST", route+"prompt", h.node.Token, "early", command, 409)
	checkDSHResumeHTTP(t, runner, "POST", route+"open", h.node.Token, "open", command, 200)
	badOpen := command
	badOpen.OpenCommandID = "command_" + strings.Repeat("2", 32)
	checkDSHResumeHTTP(t, runner, "POST", route+"prompt", h.node.Token, "different-open", badOpen, 409)
	checkDSHResumeHTTP(t, runner, "POST", route+"prompt", h.node.Token, "prompt", command, 200)
	checkDSHResumeHTTP(t, runner, "POST", route+"prompt", h.node.Token, "prompt", command, 409)
	snapBeforePause, err := s.Snapshot(t.Context(), h.ownerActor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProjectAction(t.Context(), h.ownerActor, "pause", "pause", domain.VersionRequest{ExpectedVersion: snapBeforePause.Project.Version}); err != nil {
		t.Fatal(err)
	}
	checkDSHResumeHTTP(t, runner, "GET", h.runnerPath+"authorization", h.node.Token, "", nil, 200)
	h.now = h.now.Add(90 * time.Second)
	terminal := domain.DSHDispatchReport{Command: command, Receipt: domain.DSHFollowupTerminal{Status: "completed", ReleaseID: "command_" + strings.Repeat("3", 32), NativeRequestID: 4, OutputSHA256: app.Hash("answer"), UsedSeconds: 2}}
	for _, key := range []string{"settle", "settle", "other-key"} {
		got := checkDSHResumeHTTP(t, runner, "POST", route+"report", h.node.Token, key, terminal, 200)
		if got.Followup.Dispatch.Receipt != terminal.Receipt || got.Followup.Dispatch.ChargedSeconds != 45 || got.State != domain.DSHResumeConfirmed {
			t.Fatal(got)
		}
	}
	terminal.Receipt.OutputSHA256 = app.Hash("new answer")
	checkDSHResumeHTTP(t, runner, "POST", route+"report", h.node.Token, "changed", terminal, 409)
	snap, err := s.Snapshot(t.Context(), h.ownerActor)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range snap.Tasks {
		if task.ID == h.task.ID && (task.UsedSeconds != h.task.UsedSeconds+45 || task.ReservedSeconds != 0 || task.Generation != h.task.Generation) {
			t.Fatal(task)
		}
	}
	raw, err := json.Marshal(snap)
	if err != nil || strings.Contains(string(raw), "第二问 A") {
		t.Fatal("plaintext in snapshot")
	}
	if err := s.DB.View(t.Context(), func(tx *store.Tx) error {
		var text string
		if err := tx.Get("dsh_followup_input", ref.DispatchID, &text); err == nil {
			t.Fatal("body available after take")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDSHDispatchWithdrawalDeadlineAndMissingTerminal(t *testing.T) {
	for _, scenario := range []string{"withdraw-before-take", "withdraw-before-prompt", "deadline-before-prompt", "pause-before-prompt", "revoked-node", "missing-terminal"} {
		t.Run(scenario, func(t *testing.T) {
			h, in := dispatchFixture(t)
			admin, r := h.server.AdminHandler(), h.server.RunnerHandler()
			record := checkDSHResumeHTTP(t, admin, "POST", h.ownerPath+"/dispatch-followup", h.owner, "confirm", in, 200)
			ref := record.DispatchClaim()
			p := "/api/v1/runs/" + h.run.ID + "/dsh-dispatch-"
			release := domain.DSHFollowupResourceRelease{HoldID: ref.HoldID, ConfirmationID: ref.ConfirmationID}
			if scenario == "withdraw-before-take" {
				checkDSHResumeHTTP(t, admin, "POST", h.ownerPath+"/release-followup", h.owner, "withdraw", release, 200)
				checkDSHResumeHTTP(t, r, "POST", p+"take", h.node.Token, "late", ref, 409)
				h.verifyAccounts(t, 0)
				return
			}
			if w := serveDSHCorrectionHTTP(r, "POST", p+"take", h.node.Token, "take", ref); w.Code != 200 {
				t.Fatal(w.Body.String())
			}
			c := domain.DSHDispatchCommand{Claim: ref, OpenCommandID: "command_" + strings.Repeat("1", 32)}
			checkDSHResumeHTTP(t, r, "POST", p+"open", h.node.Token, "open", c, 200)
			want := 409
			switch scenario {
			case "withdraw-before-prompt":
				checkDSHResumeHTTP(t, admin, "POST", h.ownerPath+"/release-followup", h.owner, "withdraw", release, 200)
			case "deadline-before-prompt":
				h.now = time.UnixMilli(record.Followup.ResourceHold.UntilMS)
			case "pause-before-prompt":
				snap, err := h.server.Service.Snapshot(t.Context(), h.ownerActor)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = h.server.Service.ProjectAction(t.Context(), h.ownerActor, "pause", "pause", domain.VersionRequest{ExpectedVersion: snap.Project.Version}); err != nil {
					t.Fatal(err)
				}
			case "revoked-node":
				checkDSHCorrectionHTTP(t, admin, "POST", "/api/v1/nodes/"+h.run.NodeID+"/revoke", h.owner, "revoke", nil, 200)
				want = 401
			case "missing-terminal":
				checkDSHResumeHTTP(t, r, "POST", p+"prompt", h.node.Token, "prompt", c, 200)
				u := domain.DSHDispatchReport{Command: c, Receipt: domain.DSHFollowupTerminal{Status: "unknown"}}
				checkDSHResumeHTTP(t, r, "POST", p+"report", h.node.Token, "unknown", u, 200)
				checkDSHResumeHTTP(t, admin, "POST", h.ownerPath+"/release-followup", h.owner, "release-unknown", release, 409)
			}
			checkDSHResumeHTTP(t, r, "POST", p+"prompt", h.node.Token, "no-dispatch", c, want)
			h.now = h.now.Add(time.Minute)
			if err := h.server.Service.ExpireDSHResourceHolds(t.Context()); err != nil {
				t.Fatal(err)
			}
			h.verifyAccounts(t, h.input.Seconds)
		})
	}
}

func TestDSHDispatchReportRechecksOriginalAssignmentAfterRunnerRead(t *testing.T) {
	h, in := dispatchFixture(t)
	admin, runner := h.server.AdminHandler(), h.server.RunnerHandler()
	record := checkDSHResumeHTTP(t, admin, "POST", h.ownerPath+"/dispatch-followup", h.owner, "confirm", in, 200)
	ref := record.DispatchClaim()
	p := "/api/v1/runs/" + h.run.ID + "/dsh-dispatch-"
	if w := serveDSHCorrectionHTTP(runner, "POST", p+"take", h.node.Token, "take", ref); w.Code != 200 {
		t.Fatal(w.Code)
	}
	cmd := domain.DSHDispatchCommand{Claim: ref, OpenCommandID: "command_" + strings.Repeat("a", 32)}
	checkDSHResumeHTTP(t, runner, "POST", p+"open", h.node.Token, "open", cmd, 200)
	checkDSHResumeHTTP(t, runner, "POST", p+"prompt", h.node.Token, "prompt", cmd, 200)
	checkDSHResumeHTTP(t, runner, "GET", "/api/v1/runs/"+h.run.ID+"/dsh-resume-authorization", h.node.Token, "", nil, 200)
	before, err := h.server.Service.Snapshot(t.Context(), h.ownerActor)
	if err != nil {
		t.Fatal(err)
	}
	if w := serveDSHCorrectionHTTP(admin, "POST", "/api/v1/project/pause", h.owner, "pause", domain.VersionRequest{ExpectedVersion: before.Project.Version}); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	checkDSHResumeHTTP(t, admin, "GET", h.ownerPath, h.owner, "", nil, 200)
	checkDSHResumeHTTP(t, runner, "GET", h.runnerPath+"authorization", h.node.Token, "", nil, 200)
	other := h.register(t, "other-receipt-reader")
	checkDSHResumeHTTP(t, runner, "GET", h.runnerPath+"authorization", other.Token, "", nil, 404)
	checkDSHResumeHTTP(t, runner, "POST", p+"prompt", h.node.Token, "no-further-prompt", cmd, 409)
	err = h.server.Service.DB.Update(t.Context(), func(tx *store.Tx) error {
		var run domain.Run
		if err := tx.Get("run", h.run.ID, &run); err != nil {
			return err
		}
		run.Generation++
		return tx.Put("run", run.ID, run)
	})
	if err != nil {
		t.Fatal(err)
	}
	report := domain.DSHDispatchReport{Command: cmd, Receipt: domain.DSHFollowupTerminal{Status: "completed", ReleaseID: "command_" + strings.Repeat("b", 32), NativeRequestID: 3, OutputSHA256: app.Hash("result"), UsedSeconds: 1}}
	checkDSHResumeHTTP(t, runner, "POST", p+"report", h.node.Token, "original-report", report, 409)
	h.verifyAccounts(t, h.input.Seconds)
}
