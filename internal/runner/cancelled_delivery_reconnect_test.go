package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/httpapi"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

// This fake is deliberately incapable of any remote write. The persisted
// receipt represents the last local test, not branch or merge authority.
type cancelledDeliveryNoRemote struct{}

func (cancelledDeliveryNoRemote) UpdateWorkBranch(context.Context, string, string, string, gitops.OID, gitops.OID) error {
	return errors.New("unexpected remote branch mutation")
}
func (cancelledDeliveryNoRemote) Ensure(context.Context, domain.PullRequestSpec) (domain.PullRequestStatus, error) {
	return domain.PullRequestStatus{}, errors.New("unexpected PR mutation")
}
func (cancelledDeliveryNoRemote) Inspect(context.Context, domain.PullRequestSpec) (domain.PullRequestStatus, error) {
	return domain.PullRequestStatus{}, errors.New("unexpected PR inspection")
}
func (cancelledDeliveryNoRemote) Merge(context.Context, domain.PullRequestSpec) (string, error) {
	return "", errors.New("unexpected merge mutation")
}

func persistCancelledDeliveryFixture(t *testing.T, r *Runner, g nodedelivery.Grant) {
	t.Helper()
	w := nodedelivery.Worker{DataDir: r.config.DataDir, WorkDir: filepath.Join(r.config.DataDir, "work"), NodeID: g.NodeID,
		Branches: cancelledDeliveryNoRemote{}, Pulls: cancelledDeliveryNoRemote{},
		Authorize: func(_ context.Context, _ nodedelivery.Grant, action string) error {
			if action != "test" {
				return errors.New("unexpected operation")
			}
			return nil
		},
		Test: func(_ context.Context, g nodedelivery.Grant) (nodedelivery.Evidence, error) {
			return nodedelivery.Evidence{Head: g.Spec.Head, Quiescent: true, SelfReview: "reviewed", Checks: []domain.CheckResult{{Name: g.Checks[0].Name, Passed: true}}}, nil
		}}
	receipt, err := w.Advance(t.Context(), g)
	if err != nil || receipt.Stage != "branch_pending" {
		t.Fatal("durable test receipt not created", err)
	}
	if _, err = nodedelivery.PreparedReceipt(r.config.DataDir, g, ""); err != nil {
		t.Fatal(err)
	}
}
func TestCancelledDeliveryReceiptReconnectUnblocksNewTask(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir := t.TempDir()
	source, _, base := intentRepository(t, dir, true)
	db, err := store.Open(filepath.Join(dir, "center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := app.New(db, filepath.Join(dir, "center"))
	owner := app.Actor{ID: "owner", Role: "owner"}
	p := domain.Project{Name: "Fixture", RepositoryURL: source, TargetBranch: "main", Checks: []domain.Check{{Name: "check", Command: "git", Args: []string{"status"}, TimeoutSeconds: 10}}, TotalBudgetSeconds: 10000}
	raw, err := s.CreateProject(ctx, owner, "project", p)
	p = decodeIntent[domain.Project](t, raw, err)
	seedRunnerBaseline(t, s)
	p, err = s.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pair := func(id string) domain.RegisterResponse {
		raw, err := s.CreatePairing(ctx, owner, "pair-"+id, id)
		p := decodeIntent[map[string]string](t, raw, err)
		res, err := s.Register(ctx, domain.RegisterRequest{Code: p["code"], Name: id, Platform: "test", Capacity: 1})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	registered, other := pair("runner"), pair("other")
	node, err := s.Authenticate(ctx, registered.Token)
	if err != nil {
		t.Fatal(err)
	}
	shareRaw, err := s.CreateWorkShare(ctx, owner, "share", domain.WorkShareCreateRequest{Title: "Share", NodeID: node.NodeID})
	share := decodeIntent[domain.WorkShare](t, shareRaw, err)
	create := func(name, tool, path string) domain.Task {
		raw, err := s.CreateTask(ctx, owner, "task-"+name, domain.Task{Title: name, Description: "Synthetic fixture", Acceptance: "Synthetic", Tool: tool, AllowedPaths: []string{path}, WorkShareID: share.ID, BudgetSeconds: 120, MaxRunSeconds: 60})
		task := decodeIntent[domain.Task](t, raw, err)
		raw, err = s.TaskAction(ctx, owner, "approve-"+name, task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version})
		return decodeIntent[domain.Task](t, raw, err)
	}
	original := create("Original", "codex", "test/**")
	raw, err = s.Claim(ctx, node, "original-claim", domain.ClaimRequest{Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true}}, AssignmentContextVersion: domain.AssignmentContextVersion, ProgressVersion: domain.ProgressVersion, ScopeContinuationVersion: 1}, base.String())
	assignment := decodeIntent[domain.Assignment](t, raw, err)
	if assignment.Task.ID != original.ID {
		t.Fatal("original task not claimed")
	}
	// Persist a synthetic historical node-delivery record equivalent to the
	// Center's prepared candidate. App-level tests cover actual grant issuing;
	// this fixture uses a local Git origin so later claim needs no GitHub.
	head := strings.Repeat("a", 40)
	candidate := domain.Candidate{ID: "cand_cancelled_fixture", Version: 1, TaskID: original.ID, SourceRunID: assignment.Run.ID, AuthorizationVersion: assignment.Run.AuthorizationVersion, PolicyVersion: assignment.Run.PolicyVersion, BaselineVersion: assignment.Run.BaselineVersion, BaselineDigest: assignment.Run.BaselineDigest, Base: base.String(), Main: base.String(), Head: head, Commit: head, State: "reviewing"}
	g := nodedelivery.Grant{DeliveryID: "delivery_cancelled_fixture", ProjectID: p.ID, TaskID: original.ID, NodeID: node.NodeID, RunID: assignment.Run.ID, CandidateID: candidate.ID, Generation: assignment.Run.Generation, AuthorizationVersion: assignment.Run.AuthorizationVersion, PolicyVersion: assignment.Run.PolicyVersion, Checks: p.Checks, AllowedPaths: assignment.Task.AllowedPaths, ProtectedPaths: p.ProtectedPaths,
		Spec: domain.PullRequestSpec{Repository: "owner/repo", Branch: "coordica/" + original.ID, TargetBranch: "main", Head: head, Base: base.String(), Title: original.Title, RequiredChecks: []string{"ci"}}}
	candidate.NodeDelivery = &domain.NodeDeliverySummary{NodeID: node.NodeID, Phase: "test", Head: head}
	if err = s.DB.Update(ctx, func(tx *store.Tx) error {
		run := assignment.Run
		run.State = "succeeded"
		run.Quiescent = true
		run.Head = head
		if err := tx.Put("run", run.ID, run); err != nil {
			return err
		}
		task := assignment.Task
		task.State = "awaiting_integration"
		task.CurrentRunID = ""
		task.CurrentCandidateID = candidate.ID
		if err := tx.Put("task", task.ID, task); err != nil {
			return err
		}
		if err := tx.Put("candidate", candidate.ID, candidate); err != nil {
			return err
		}
		return tx.Put("node_delivery", task.ID, struct {
			Grant nodedelivery.Grant
			Phase string
		}{g, "test"})
	}); err != nil {
		t.Fatal(err)
	}
	raw, err = s.TaskAction(ctx, owner, "cancel", original.ID, "cancel", domain.VersionRequest{ExpectedVersion: assignment.Task.Version})
	cancelled := decodeIntent[domain.Task](t, raw, err)
	if cancelled.State != "cancelled" {
		t.Fatal("Owner cancel failed")
	}
	next := create("Unrelated", "fixture-claim", "src/**")
	var before domain.Candidate
	if err = s.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("candidate", candidate.ID, &before) }); err != nil {
		t.Fatal(err)
	}
	actual := (&httpapi.Server{Service: s, Integration: &app.Integrator{Service: s, Git: gitops.New("git")}}).RunnerHandler()
	var accepted, claimCalls atomic.Int32
	claimed := make(chan domain.Assignment, 1)
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		rec := httptest.NewRecorder()
		actual.ServeHTTP(rec, req)
		if req.URL.Path == "/api/v1/runner/node-delivery/receipt" && rec.Code == http.StatusOK {
			if accepted.Add(1) == 1 {
				out.WriteHeader(http.StatusServiceUnavailable)
				return
			} // first persisted ACK lost
		}
		if req.URL.Path == "/api/v1/runner/claim" {
			claimCalls.Add(1)
			if accepted.Load() < 2 {
				t.Error("new claim before original authenticated replay ACK")
			}
			if rec.Code == http.StatusOK {
				var a domain.Assignment
				if json.Unmarshal(rec.Body.Bytes(), &a) == nil && a.Run.ID != "" {
					claimed <- a
					// A real claim committed; do not let test Runner start model.
					cancel()
					out.WriteHeader(http.StatusServiceUnavailable)
					return
				}
			}
		}
		for k, vs := range rec.Header() {
			for _, v := range vs {
				out.Header().Add(k, v)
			}
		}
		out.WriteHeader(rec.Code)
		_, _ = out.Write(rec.Body.Bytes())
	}))
	defer server.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := func(id, token, folder string) Config {
		overrides := map[string]string{}
		for _, d := range agent.BuiltinDefinitions() {
			overrides[d.ID] = filepath.Join(dir, "unavailable", d.ID)
		}
		return Config{CenterURL: server.URL, NodeID: id, Token: token, DataDir: filepath.Join(dir, folder), Capacity: 1, PollInterval: 10 * time.Millisecond, Executables: overrides, Tools: []agent.Definition{{ID: "fixture-claim", Executables: []string{exe}, VersionArgs: []string{"-test.run=^$"}, Protocol: agent.ProtocolCodex, Cancel: true}}}
	}
	r, err := New(cfg(node.NodeID, registered.Token, "runner"))
	if err != nil {
		t.Fatal(err)
	}
	r.windowsPreflight = false // paired fixture is not a Windows native sandbox node
	r.execute = func(context.Context, agent.Request, func(agent.Event)) (agent.Result, error) {
		t.Error("unexpected agent execution")
		return agent.Result{}, errors.New("fixture")
	}
	r.OnEvent = func(Event) {}
	persistCancelledDeliveryFixture(t, r, g)
	foreign, err := New(cfg(other.NodeID, other.Token, "runner"))
	if err != nil {
		t.Fatal(err)
	}
	if unsettled, err := foreign.flushNodeDelivery(ctx); !unsettled || err == nil {
		t.Fatal("foreign receipt cleared", err)
	}
	bad, err := New(cfg(node.NodeID, registered.Token, "wrong"))
	if err != nil {
		t.Fatal(err)
	}
	wrong := g
	wrong.PolicyVersion++
	persistCancelledDeliveryFixture(t, bad, wrong)
	if unsettled, err := bad.flushNodeDelivery(ctx); !unsettled || err == nil {
		t.Fatal("wrong receipt cleared", err)
	}
	if err = r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-claimed:
		if a.Task.ID != next.ID || a.Run.NodeID != node.NodeID {
			t.Fatal("wrong subsequent assignment")
		}
	default:
		t.Fatal("unrelated task not claimed")
	}
	if accepted.Load() != 2 || claimCalls.Load() != 1 {
		t.Fatal("unexpected receipt/claim count", accepted.Load(), claimCalls.Load())
	}
	pending, err := nodedelivery.PendingReceipts(r.config.DataDir, false)
	if err != nil || len(pending) != 0 {
		t.Fatal("exact receipt still unsettled", err)
	}
	pending, err = nodedelivery.PendingReceipts(bad.config.DataDir, false)
	if err != nil || len(pending) != 1 {
		t.Fatal("wrong receipt was removed", err)
	}
	if err = s.DB.View(t.Context(), func(tx *store.Tx) error {
		var after domain.Candidate
		var task domain.Task
		if err := tx.Get("candidate", candidate.ID, &after); err != nil {
			return err
		}
		if err := tx.Get("task", original.ID, &task); err != nil {
			return err
		}
		if !reflect.DeepEqual(before, after) || task.State != "cancelled" {
			t.Fatal("quarantine restored publication authority")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
