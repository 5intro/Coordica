package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

type dshCorrectionFixture struct {
	*boundaryFixture
	ownerActor app.Actor
	task       domain.Task
	run        domain.Run
	initial    domain.DSHBindingLinkRequest
	report     domain.DSHBindingLinkCorrectionReport
}

func newDSHCorrectionFixture(t *testing.T) dshCorrectionFixture {
	t.Helper()
	return newDSHCorrectionFixtureWithSession(t, "synthetic-released-native-session")
}

func newDSHCorrectionFixtureWithSession(t *testing.T, sessionID string) dshCorrectionFixture {
	t.Helper()
	f := newBoundaryFixture(t)
	owner, assignment := claimDSHLinkFixture(t, f)
	s := f.server.Service
	r := domain.CompleteRequest{Generation: assignment.Run.Generation, Status: "stopped", Quiescent: true,
		IntentStatus: "blocked", SessionID: sessionID}
	checkDSHCorrectionHTTP(t, f.server.RunnerHandler(), "POST", "/api/v1/runs/"+assignment.Run.ID+"/complete",
		f.node.Token, "stop", r, 200)
	state, err := s.Snapshot(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	task, run := state.Tasks[0], state.Runs[0]
	scope := domain.DSHBindingLinkRequest{RunID: run.ID, NodeID: run.NodeID, TaskVersion: task.Version,
		RunVersion: run.Version, RunGeneration: run.Generation, BindingID: "session_" + strings.Repeat("a", 32),
		BindingVersion: 6, BindingGeneration: 1}
	postDSHLinkWithKey(t, f, task.ID, "original", scope, 200)
	derived := scope
	derived.BindingID = "session_" + strings.Repeat("b", 32)
	return dshCorrectionFixture{boundaryFixture: f, ownerActor: owner, task: task, run: run, initial: scope,
		report: domain.DSHBindingLinkCorrectionReport{
			ExpectedRevision: 1, Scope: derived, NativeSessionDigest: app.Hash(r.SessionID),
		}}
}

func serveDSHCorrectionHTTP(handler http.Handler, method, path, token, key string, value any) *httptest.ResponseRecorder {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	r := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	r.Host = "127.0.0.1:8080"
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func checkDSHCorrectionHTTP(t *testing.T, handler http.Handler, method, path, token, key string, value any, want int) domain.DSHBindingLink {
	t.Helper()
	w := serveDSHCorrectionHTTP(handler, method, path, token, key, value)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	var link domain.DSHBindingLink
	if err := json.Unmarshal(w.Body.Bytes(), &link); want == 200 && err != nil {
		t.Fatal(err)
	}
	return link
}

func TestDSHBindingCorrectionSupersedesOnlyTheConfirmedProposal(t *testing.T) {
	f := newDSHCorrectionFixture(t)
	admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
	read := "/api/v1/dsh-binding-links/" + f.run.ID
	stage := "/api/v1/runs/" + f.run.ID + "/dsh-binding-link-correction"
	confirm := read + "/confirm-correction"
	other := f.register(t, "Wrong node")

	checkDSHCorrectionHTTP(t, runner, "POST", stage, f.owner, "owner-stage", f.report, 403)
	checkDSHCorrectionHTTP(t, runner, "POST", stage, other.Token, "foreign", f.report, 404)
	bad := f.report
	bad.NativeSessionDigest = app.Hash("different-session")
	checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "digest", bad, 409)
	bad = f.report
	bad.Scope.RunGeneration++
	checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "generation", bad, 409)
	// Pre-revision records keep their existing meaning after an upgrade.
	err := f.server.Service.DB.Update(t.Context(), func(tx *store.Tx) error {
		return tx.Put("dsh_binding_link", f.run.ID, domain.DSHBindingLink{
			TaskID: f.task.ID, Scope: f.initial, Status: domain.DSHBindingLinkPending})
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.server.Service.Snapshot(t.Context(), f.ownerActor)
	if err != nil {
		t.Fatal(err)
	}
	staged := checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "stage", f.report, 200)
	if staged.Revision != 1 || staged.Scope != f.initial || staged.Correction == nil || staged.Correction.Scope != f.report.Scope {
		t.Fatalf("stage adopted the proposal or lost the old link: %+v", staged)
	}
	if readBack := checkDSHCorrectionHTTP(t, admin, "GET", read, f.owner, "", nil, 200); !reflect.DeepEqual(readBack, staged) {
		t.Fatal("Owner did not see the exact staged proposal")
	}
	if replay := checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "stage", f.report, 200); !reflect.DeepEqual(replay, staged) {
		t.Fatal("staging replay changed the proposal")
	}
	bad = f.report
	bad.Scope.BindingID = "session_" + strings.Repeat("c", 32)
	checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "competing", bad, 409)
	approval := domain.DSHBindingLinkCorrectionConfirm{ExpectedRevision: 1, CorrectionID: staged.Correction.ID}
	wrongID := approval
	wrongID.CorrectionID = "another-proposal"
	checkDSHCorrectionHTTP(t, admin, "POST", confirm, f.owner, "wrong-id", wrongID, 409)
	checkDSHCorrectionHTTP(t, admin, "POST", confirm, f.node.Token, "node-confirm", approval, 403)
	replacement := checkDSHCorrectionHTTP(t, admin, "POST", confirm, f.owner, "confirm", approval, 200)
	if replacement.Revision != 2 || replacement.Scope != f.report.Scope || replacement.Correction != nil ||
		replacement.Status != domain.DSHBindingLinkPending {
		t.Fatalf("invalid replacement: %+v", replacement)
	}
	if replay := checkDSHCorrectionHTTP(t, admin, "POST", confirm, f.owner, "confirm", approval, 200); replay != replacement {
		t.Fatal("the exact confirmed replay did not return the original response")
	}
	checkDSHCorrectionHTTP(t, admin, "POST", confirm, f.owner, "stale-new-key", approval, 409)
	checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "stage", f.report, 409)
	postDSHLinkWithKey(t, f.boundaryFixture, f.task.ID, "original", f.initial, 409)

	db, err := store.Open(filepath.Join(f.server.Service.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cold := &Server{Service: app.New(db, f.server.Service.Dir)}
	if got := checkDSHCorrectionHTTP(t, cold.AdminHandler(), "GET", read, f.owner, "", nil, 200); got != replacement {
		t.Fatal("reopening lost the replacement")
	}
	err = db.View(t.Context(), func(tx *store.Tx) error {
		var archived domain.DSHBindingLink
		if err := tx.Get("dsh_binding_link_history", f.run.ID+":1", &archived); err != nil {
			return err
		}
		if !reflect.DeepEqual(archived, staged) {
			t.Fatalf("archived decision changed: %+v", archived)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	after, err := cold.Service.Snapshot(t.Context(), f.ownerActor)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Events) != len(before.Events)+2 {
		t.Fatal("expected one stage and one confirm audit event")
	}
	before.Events, after.Events = nil, nil
	if !reflect.DeepEqual(before, after) {
		t.Fatal("correction changed task, execution, budget, policy or candidate state")
	}
}

func TestDSHBindingCorrectionRejectsInvalidatedApproval(t *testing.T) {
	for _, change := range []string{"revoked", "reassigned"} {
		t.Run(change, func(t *testing.T) {
			f := newDSHCorrectionFixture(t)
			s := f.server.Service
			admin, runner := f.server.AdminHandler(), f.server.RunnerHandler()
			stage := "/api/v1/runs/" + f.run.ID + "/dsh-binding-link-correction"
			confirm := "/api/v1/dsh-binding-links/" + f.run.ID + "/confirm-correction"
			staged := checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "stage", f.report, 200)
			approval := domain.DSHBindingLinkCorrectionConfirm{ExpectedRevision: 1, CorrectionID: staged.Correction.ID}
			if change == "revoked" {
				checkDSHCorrectionHTTP(t, admin, "POST", "/api/v1/nodes/"+f.run.NodeID+"/revoke", f.owner, "revoke", nil, 200)
				checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "stage", f.report, 401)
				checkDSHCorrectionHTTP(t, admin, "POST", confirm, f.owner, "confirm", approval, 403)
				return
			}
			other := f.register(t, "Replacement")
			replacement, err := s.Authenticate(t.Context(), other.Token)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.TaskAction(t.Context(), f.ownerActor, "resume", f.task.ID, "resume",
				domain.VersionRequest{ExpectedVersion: f.task.Version}); err != nil {
				t.Fatal(err)
			}
			result, err := s.Claim(t.Context(), replacement, "replacement", dshLinkClaim(), strings.Repeat("a", 40))
			var next domain.Assignment
			if err != nil || json.Unmarshal(result, &next) != nil || next.Run.NodeID != replacement.NodeID ||
				next.Run.Generation != f.run.Generation+1 {
				t.Fatalf("task did not get a new assignment: %s %v", result, err)
			}
			checkDSHCorrectionHTTP(t, runner, "POST", stage, f.node.Token, "stage", f.report, 409)
			checkDSHCorrectionHTTP(t, admin, "POST", confirm, f.owner, "confirm", approval, 409)
		})
	}
}

func TestDSHBindingCorrectionSerializesCompetingSuggestionsAndApprovals(t *testing.T) {
	f := newDSHCorrectionFixture(t)
	runner, admin := f.server.RunnerHandler(), f.server.AdminHandler()
	stage := "/api/v1/runs/" + f.run.ID + "/dsh-binding-link-correction"
	read := "/api/v1/dsh-binding-links/" + f.run.ID
	competing := f.report
	competing.Scope.BindingID = "session_" + strings.Repeat("c", 32)
	race := func(handler http.Handler, path, token string, first, second any) {
		t.Helper()
		start := make(chan struct{})
		statuses := make(chan int, 2)
		post := func(key string, value any) {
			<-start
			statuses <- serveDSHCorrectionHTTP(handler, "POST", path, token, key, value).Code
		}
		go post("first-"+path, first)
		go post("second-"+path, second)
		close(start)
		count := map[int]int{<-statuses: 1}
		count[<-statuses]++
		if count[200] != 1 || count[409] != 1 {
			t.Fatalf("expected exactly one winner on %s: %v", path, count)
		}
	}
	race(runner, stage, f.node.Token, f.report, competing)
	got := checkDSHCorrectionHTTP(t, admin, "GET", read, f.owner, "", nil, 200)
	if got.Correction == nil || got.Scope != f.initial {
		t.Fatalf("stage selected live binding: %+v", got)
	}
	approval := domain.DSHBindingLinkCorrectionConfirm{ExpectedRevision: 1, CorrectionID: got.Correction.ID}
	race(admin, read+"/confirm-correction", f.owner, approval, approval)
	confirmed := checkDSHCorrectionHTTP(t, admin, "GET", read, f.owner, "", nil, 200)
	if confirmed.Revision != 2 || confirmed.Scope != got.Correction.Scope || confirmed.Correction != nil {
		t.Fatalf("a concurrent confirm replaced the wrong revision: %+v", confirmed)
	}
}
