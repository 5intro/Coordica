package nodedelivery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/localfile"
)

// Only the fixed fake repository may reach the loopback server. Never fall
// through to an external transport, including on unexpected requests.
type loopbackGitHub struct{ server *httptest.Server }

func (l loopbackGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "api.github.com" || !strings.HasPrefix(r.URL.Path, "/repos/owner/repo/") {
		return nil, errors.New("unexpected HTTP destination")
	}
	local := r.Clone(r.Context())
	local.URL.Scheme = "http"
	local.URL.Host = l.server.Listener.Addr().String()
	local.Host = local.URL.Host
	return l.server.Client().Transport.RoundTrip(local)
}

type deliveryHTTPFixture struct {
	t               *testing.T
	grant           Grant
	mu              sync.Mutex
	gate            string
	creates, merges int
}

func (f *deliveryHTTPFixture) setGate(gate string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gate = gate
}

func (f *deliveryHTTPFixture) pull() map[string]any {
	g, gate := f.grant, f.gate
	head := g.Spec.Head
	if gate == "other_head" {
		head = g.Spec.Base
	}
	number := 7
	if gate == "other_pr" {
		number++
	}
	state, commit := "open", ""
	if gate == "confirmed" {
		state, commit = "closed", strings.Repeat("c", 40)
	}
	identity := func(sha, ref string) any {
		return map[string]any{"sha": sha, "ref": ref, "repo": map[string]string{"full_name": g.Spec.Repository}}
	}
	return map[string]any{"number": number, "state": state, "merged": state == "closed", "merge_commit_sha": commit,
		"head": identity(head, g.Spec.Branch), "base": identity(g.Spec.Base, "main"), "mergeable": true, "mergeable_state": "clean"}
}

func (f *deliveryHTTPFixture) statuses() []any {
	gate := f.gate
	statuses := []any{}
	if gate != "missing_approval" {
		statuses = append(statuses, map[string]any{"context": domain.ReviewCheckContext, "id": 1, "state": "success"})
	}
	if gate != "missing_ci" {
		ci := "success"
		if gate == "failed_ci" {
			ci = "failure"
		}
		statuses = append(statuses, map[string]any{"context": "ci", "id": 2, "state": ci})
	}
	return statuses
}

func dropDeliveryResponse(t *testing.T, out http.ResponseWriter) {
	conn, _, err := out.(http.Hijacker).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	conn.Close()
}

func (f *deliveryHTTPFixture) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, g, gate := f.t, f.grant, f.gate
	if r.Header.Get("Authorization") != "Bearer synthetic" {
		t.Error("unexpected authorization")
		out.WriteHeader(401)
		return
	}
	write := func(v any) {
		if err := json.NewEncoder(out).Encode(v); err != nil {
			t.Error(err)
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/repos/owner/repo")
	switch r.Method + " " + path {
	case "GET /pulls":
		if r.URL.Query().Get("head") != "owner:"+g.Spec.Branch || r.URL.Query().Get("base") != "main" {
			t.Error("wrong PR lookup")
		}
		if f.creates == 0 {
			write([]any{})
			return
		}
		if gate == "lost_pr" {
			out.WriteHeader(503)
			return
		}
		write([]any{map[string]int{"number": 7}})
	case "POST /pulls":
		f.creates++
		dropDeliveryResponse(t, out)
	case "GET /pulls/7":
		if gate == "forbidden" {
			out.WriteHeader(403)
			return
		}
		write(f.pull())
	case "GET /commits/" + g.Spec.Head + "/check-runs":
		write(map[string]any{"check_runs": []any{}})
	case "GET /commits/" + g.Spec.Head + "/statuses":
		write(f.statuses())
	case "GET /pulls/7/reviews":
		if gate == "changes" {
			write([]any{map[string]any{"id": 1, "state": "CHANGES_REQUESTED", "commit_id": g.Spec.Head, "user": map[string]string{"login": "fixture"}}})
		} else {
			write([]any{})
		}
	case "GET /branches/main/protection":
		write(map[string]any{"enforce_admins": map[string]bool{"enabled": true},
			"required_status_checks": map[string]any{"strict": gate != "weak_protection", "contexts": []string{"ci", domain.ReviewCheckContext}}})
	case "PUT /pulls/7/merge":
		if gate != "lost_merge" && gate != "permission" && gate != "blocked" {
			t.Errorf("unexpected merge with gate %q", gate)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["sha"] != g.Spec.Head || body["merge_method"] != "merge" {
			t.Error("missing expected SHA or merge method")
		}
		if gate == "permission" {
			out.WriteHeader(403)
			return
		}
		if gate == "blocked" {
			out.WriteHeader(405)
			return
		}
		f.merges++
		dropDeliveryResponse(t, out)
	default:
		t.Error("unexpected mutation or lookup", r.Method, path)
		out.WriteHeader(400)
	}
}

func TestNodeDeliveryHTTPRecoveryAndGates(t *testing.T) {
	ctx := context.Background()
	w, g, remote := fixture(t)
	token := filepath.Join(t.TempDir(), "fixture-token")
	restart := func() (Worker, error) {
		worker, err := GitHubWorker(w.DataDir, w.WorkDir, w.NodeID, g.Spec.Repository, token, gitops.New("git"), w.Authorize, w.Test)
		worker.Branches = remote
		return worker, err
	}
	if _, err := restart(); err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("missing local credential not safely rejected")
	}
	if err := localfile.WritePrivate(token, []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	worker := func() Worker {
		next, err := restart()
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	host := &deliveryHTTPFixture{t: t, grant: g}
	server := httptest.NewServer(host)
	defer server.Close()
	original := http.DefaultTransport
	http.DefaultTransport = loopbackGitHub{server}
	defer func() { http.DefaultTransport = original }()
	step(t, worker(), g, "branch_pending")
	step(t, worker(), g, "pr_pending")
	host.setGate("lost_pr")
	if r, err := worker().Advance(ctx, g); err == nil || r.Stage != "pr_pending" {
		t.Fatal("missing lost PR response", err)
	}
	host.setGate("missing_ci")
	step(t, worker(), g, "review_wait")
	for _, gate := range []string{"missing_ci", "failed_ci", "missing_approval", "changes", "weak_protection",
		"forbidden", "other_head", "other_pr", "permission", "blocked"} {
		host.setGate(gate)
		r, err := worker().Advance(ctx, g)
		if err == nil || r.Stage != "review_wait" {
			t.Errorf("%s must wait before entering uncertain merge, got %s, %v", gate, r.Stage, err)
		}
	}
	host.setGate("lost_merge")
	if r, err := worker().Advance(ctx, g); err == nil || r.Stage != "merge_pending" {
		t.Fatal("lost merge was not pending", err)
	}
	host.setGate("stale_open")
	for i := 0; i < 2; i++ {
		if r, err := worker().Advance(ctx, g); err == nil || r.Stage != "merge_pending" {
			t.Fatal("stale observation ended reconciliation", err)
		}
	}
	host.setGate("confirmed")
	step(t, worker(), g, "merged")
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.creates != 1 || host.merges != 1 {
		t.Fatalf("remote requests: create=%d merge=%d", host.creates, host.merges)
	}
}
