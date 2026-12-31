package httpapi

import (
	"context"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/relay"
	"coordica/internal/store"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Exercise the production Runner handler through both TLS transports. Git,
// certificates, tokens and project are disposable local fixtures.
func TestWorkShareClaimOverDirectAndRelay(t *testing.T) {
	for _, mode := range []string{"direct", "relay"} {
		t.Run(mode, func(t *testing.T) {
			f := newBoundaryFixture(t)
			ctx := t.Context()
			other := f.register(t, "First node")
			binary, err := exec.LookPath("git")
			if err != nil {
				t.Skip("Git unavailable")
			}
			git := gitops.New(binary)
			repo := filepath.Join(t.TempDir(), "source")
			if err = git.Init(ctx, repo, false); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(repo, "sample.txt"), []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = git.CommitAll(ctx, repo, "baseline", gitops.Identity{}); err != nil {
				t.Fatal(err)
			}
			remote := filepath.Join(t.TempDir(), "remote.git")
			if err = git.Init(ctx, remote, true); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, binary, "--no-pager", "-c", "core.hooksPath="+os.DevNull, "-c", "protocol.file.allow=always", "-C", repo, "push", "--", remote, "HEAD:refs/heads/main")
			for _, entry := range os.Environ() {
				key := strings.SplitN(entry, "=", 2)[0]
				if !strings.HasPrefix(key, "GIT_") && key != "GH_TOKEN" && key != "GITHUB_TOKEN" && key != "SSH_AUTH_SOCK" {
					cmd.Env = append(cmd.Env, entry)
				}
			}
			cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
			if out, e := cmd.CombinedOutput(); e != nil {
				t.Fatal(e, string(out))
			}
			owner, err := f.server.Service.Authenticate(ctx, f.owner)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.server.Service.CreateProject(ctx, owner, "project", domain.Project{Name: "Synthetic", RepositoryURL: remote, TargetBranch: "main", Checks: []domain.Check{{Name: "check", Command: binary, Args: []string{"status"}, TimeoutSeconds: 1}}}); err != nil {
				t.Fatal(err)
			}
			seedHTTPBaseline(t, f.server.Service)
			mainActor, err := f.server.Service.Authenticate(ctx, f.node.Token)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := f.server.Service.CreateWorkShare(ctx, owner, "share", domain.WorkShareCreateRequest{Title: "One", NodeID: mainActor.NodeID})
			var sh domain.WorkShare
			if err != nil || json.Unmarshal(raw, &sh) != nil {
				t.Fatal(err)
			}
			raw, err = f.server.Service.CreateTask(ctx, owner, "task", domain.Task{Title: "Task", Description: "implement", Acceptance: "test", Tool: "codex", AllowedPaths: []string{"sample.txt"}, MaxRunSeconds: 60, WorkShareID: sh.ID})
			var task domain.Task
			if err != nil || json.Unmarshal(raw, &task) != nil {
				t.Fatal(err)
			}
			if _, err = f.server.Service.TaskAction(ctx, owner, "approval", task.ID, "approve", domain.VersionRequest{ExpectedVersion: task.Version}); err != nil {
				t.Fatal(err)
			}
			// Two Runner identities, three project shares. An unbound share
			// carries ready work that neither authenticated node may consume.
			for _, title := range []string{"Two", "Three"} {
				raw, err = f.server.Service.CreateWorkShare(ctx, owner, "share"+title, domain.WorkShareCreateRequest{Title: title})
				var unbound domain.WorkShare
				if err != nil || json.Unmarshal(raw, &unbound) != nil {
					t.Fatal(err)
				}
				raw, err = f.server.Service.CreateTask(ctx, owner, "task"+title, domain.Task{Title: title, Description: "Implement " + title, Acceptance: "Test", Tool: "codex", AllowedPaths: []string{title + ".txt"}, MaxRunSeconds: 60, WorkShareID: unbound.ID})
				var waiting domain.Task
				if err != nil || json.Unmarshal(raw, &waiting) != nil {
					t.Fatal(err)
				}
				if _, err = f.server.Service.TaskAction(ctx, owner, "approval"+title, waiting.ID, "approve", domain.VersionRequest{ExpectedVersion: waiting.Version}); err != nil {
					t.Fatal(err)
				}
			}
			// Simulate a one-minute absence before the selected node returns.
			clock := time.Now().Add(time.Minute)
			f.server.Service.Now = func() time.Time { return clock }
			before, e := f.server.Service.Snapshot(ctx, owner)
			if e != nil || len(before.WorkShares) != 3 || len(before.Tasks) != 3 || len(before.Runs) != 0 || before.Tasks[0].DispatchWaitReason != "offline_node" || before.Tasks[1].DispatchWaitReason != "unbound_node" || before.Tasks[2].DispatchWaitReason != "unbound_node" {
				t.Fatalf("bad waiting state %v %+v", e, before.Tasks)
			}
			f.server.Integration.Git = git
			// Lose the selected Runner's first response only after the real
			// handler committed it. The peer still receives its normal reply.
			handler := f.server.RunnerHandler()
			loseReply := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/runner/claim" && r.Header.Get("Authorization") == "Bearer "+f.node.Token {
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, r)
					w.WriteHeader(rec.Code)
					_, _ = w.Write([]byte("{"))
					return
				}
				handler.ServeHTTP(w, r)
			})
			direct := httptest.NewTLSServer(loseReply)
			t.Cleanup(direct.Close)
			clients := []*http.Client{direct.Client(), direct.Client()}
			origin := direct.URL
			// Stop the selected Center transport before opening the same durable
			// database with a fresh application service and reconnecting it.
			stopCenter := func() { direct.Close() }
			startCenter := func(handler http.Handler) {
				srv := httptest.NewTLSServer(handler)
				t.Cleanup(srv.Close)
				clients = []*http.Client{srv.Client(), srv.Client()}
				origin = srv.URL
			}
			if mode == "relay" {
				ln, e := net.Listen("tcp", "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				port := ln.Addr().(*net.TCPAddr).Port
				ln.Close()
				dir := filepath.Join(t.TempDir(), "relay")
				if e = relay.Initialize(dir, "127.0.0.1", port); e != nil {
					t.Fatal(e)
				}
				second, e := relay.AddRunner(dir)
				if e != nil {
					t.Fatal(e)
				}
				center, e := relay.LoadClient(filepath.Join(dir, "center.json"))
				if e != nil {
					t.Fatal(e)
				}
				serverCtx, cancel := context.WithCancel(ctx)
				serverDone := make(chan error, 1)
				go func() { serverDone <- relay.ListenAndServe(serverCtx, filepath.Join(dir, "server.json")) }()
				address := direct.Listener.Addr().String()
				origin = "https://" + address
				endpoint, _ := url.Parse(origin)
				cert := direct.TLS.Certificates[0]
				var centerCancel context.CancelFunc
				var centerDone chan error
				stopCenter = func() {
					if centerCancel == nil {
						return
					}
					centerCancel()
					select {
					case e := <-centerDone:
						if e != nil {
							t.Error(e)
						}
					case <-time.After(8 * time.Second):
						t.Error("Center failed to stop")
					}
					centerCancel = nil
				}
				startCenter = func(handler http.Handler) {
					var centerCtx context.Context
					centerCtx, centerCancel = context.WithCancel(serverCtx)
					centerDone = make(chan error, 1)
					done := centerDone
					go func() {
						done <- relay.ServeCenter(centerCtx, center, &tls.Config{ServerName: endpoint.Hostname(), Certificates: []tls.Certificate{cert}}, handler)
					}()
				}
				startCenter(loseReply)
				t.Cleanup(func() {
					stopCenter()
					cancel()
					select {
					case e := <-serverDone:
						if e != nil {
							t.Error(e)
						}
					case <-time.After(8 * time.Second):
						t.Error("Relay failed to stop")
					}
				})
				roots := x509.NewCertPool()
				roots.AddCert(direct.Certificate())
				for i, name := range []string{"runner.json", second} {
					cfg, e := relay.LoadClient(filepath.Join(dir, name))
					if e != nil {
						t.Fatal(e)
					}
					rt, e := cfg.RoundTripper(origin, &tls.Config{RootCAs: roots})
					if e != nil {
						t.Fatal(e)
					}
					clients[i] = &http.Client{Transport: rt, Timeout: 15 * time.Second}
				}
			}
			// Read-only readiness. Never retry an ambiguous mutating request
			// with a different idempotency key.
			waitReady := func() {
				for i, token := range []string{f.node.Token, other.Token} {
					deadline := time.Now().Add(12 * time.Second)
					for {
						req, e := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/v1/runner/state", nil)
						if e != nil {
							t.Fatal(e)
						}
						req.Header.Set("Authorization", "Bearer "+token)
						res, e := clients[i].Do(req)
						if e == nil {
							res.Body.Close()
							if res.StatusCode == 200 {
								break
							}
						}
						if time.Now().After(deadline) {
							t.Fatalf("relay readiness timeout: %v", e)
						}
						time.Sleep(100 * time.Millisecond)
					}
				}
			}
			waitReady()
			post := func(i int, key, route string, out any) error {
				token := f.node.Token
				if i == 1 {
					token = other.Token
				}
				body, _ := json.Marshal(domain.ClaimRequest{ProgressVersion: domain.ProgressVersion, AssignmentContextVersion: domain.AssignmentContextVersion, Capabilities: []domain.Capability{{Tool: "codex", Available: true, Structured: true, Cancel: true, Review: true}}})
				req, e := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/v1/runner/"+route, strings.NewReader(string(body)))
				if e != nil {
					return e
				}
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("Idempotency-Key", key)
				req.Header.Set("Content-Type", "application/json")
				res, e := clients[i].Do(req)
				if e != nil {
					return e
				}
				defer res.Body.Close()
				data, e := io.ReadAll(res.Body)
				if e != nil {
					return e
				}
				if res.StatusCode != 200 {
					var problem domain.Problem
					if err := json.Unmarshal(data, &problem); err != nil {
						return err
					}
					return domain.Fail(problem.Code, problem.Message)
				}
				return json.Unmarshal(data, out)
			}
			claim := func(i int, key string) (*domain.Assignment, error) {
				var a *domain.Assignment
				e := post(i, key, "claim", &a)
				return a, e
			}
			var got [2]*domain.Assignment
			var errs [2]error
			var wg sync.WaitGroup
			for i := range got {
				wg.Add(1)
				go func(i int) { defer wg.Done(); got[i], errs[i] = claim(i, "initial") }(i)
			}
			wg.Wait()
			var truncated *json.SyntaxError
			if !errors.As(errs[0], &truncated) || errs[1] != nil || got[0] != nil || got[1] != nil {
				t.Fatalf("wrong claims %v %v", got, errs)
			}
			committed, e := f.server.Service.Snapshot(ctx, owner)
			if e != nil || len(committed.Runs) != 1 || committed.Runs[0].NodeID != mainActor.NodeID || committed.Runs[0].TaskID != task.ID {
				t.Fatalf("missing original directed claim: %v", e)
			}
			// Restart before the Runner has received a usable assignment.
			stopCenter()
			offlineCtx, offlineCancel := context.WithTimeout(ctx, 400*time.Millisecond)
			probe, e := http.NewRequestWithContext(offlineCtx, http.MethodGet, origin+"/api/v1/runner/state", nil)
			if e != nil {
				t.Fatal(e)
			}
			probe.Header.Set("Authorization", "Bearer "+f.node.Token)
			response, e := clients[0].Do(probe)
			offlineCancel()
			if e == nil {
				response.Body.Close()
				t.Fatal("Center transport still returned response while stopped")
			}
			dir := f.server.Service.Dir
			if err := f.server.Service.DB.Close(); err != nil {
				t.Fatal(err)
			}
			db, e := store.Open(filepath.Join(dir, "coordica.db"))
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() { db.Close() })
			newService := app.New(db, dir)
			newService.Now = func() time.Time { return clock }
			f.server = &Server{Service: newService, Integration: &app.Integrator{Service: newService, Git: git}, UI: f.server.UI}
			startCenter(f.server.RunnerHandler())
			waitReady()
			// A shutdown request can seal only the peer's empty receipt, even
			// though both nodes have the same name and used the same key.
			var receipt domain.ClaimRetirement
			var conflict *domain.Error
			if err := post(0, "initial", "claim-retire", &receipt); !errors.As(err, &conflict) || conflict.Code != "conflict" {
				t.Fatalf("shutdown did not protect the original assignment: %v", err)
			}
			if err := post(1, "initial", "claim-retire", &receipt); err != nil || receipt.Key != "initial" || receipt.State != "sealed_no_assignment" {
				t.Fatalf("empty claim was not sealed: %v", err)
			}
			original := committed.Runs[0]
			if again, e := claim(0, "initial"); e != nil || again == nil || again.Run.ID != original.ID ||
				again.Run.NodeID != mainActor.NodeID || again.Task.ID != task.ID || again.Run.Generation != original.Generation {
				t.Fatalf("receipt replay changed: %v", e)
			}
			if denied, e := claim(1, app.ID("fresh")); e != nil || denied != nil {
				t.Fatalf("same display name got duplicate claim: %v", e)
			}
			if _, e := f.server.Service.RevokeNode(ctx, owner, "revoke", mainActor.NodeID); e != nil {
				t.Fatal(e)
			}
			if replay, e := claim(0, "initial"); e == nil || replay != nil {
				t.Fatal("revoked token recovered cached delivery")
			}
			if denied, e := claim(1, "after revoke"); e != nil || denied != nil {
				t.Fatalf("revocation silently redirected work: %v", e)
			}
			snap, e := f.server.Service.Snapshot(ctx, owner)
			if e != nil || len(snap.Runs) != 1 || len(snap.Tasks) != 3 || len(snap.WorkShares) != 3 {
				t.Fatalf("duplicate run after revocation: %v", e)
			}
		})
	}
}
