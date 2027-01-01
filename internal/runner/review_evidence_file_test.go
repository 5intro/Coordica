package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/process"
)

func TestExpandedReviewEvidenceActuallyReadableInPrivateReviewClone(t *testing.T) {
	exerciseExpandedReviewSidecar(t, "success")
}

func TestExpandedReviewEvidencePrelaunchFailureSettlesStopped(t *testing.T) {
	exerciseExpandedReviewSidecar(t, "prelaunch")
}

func TestExpandedReviewEvidenceUnknownPreflightRetainsEvidence(t *testing.T) {
	exerciseExpandedReviewSidecar(t, "unknown")
}

func exerciseExpandedReviewSidecar(t *testing.T, mode string) {
	base, bundle := reviewFailureSource(t)
	now := time.Now()
	var result domain.CompleteRequest
	var f domain.ReviewEvidenceFile
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/input.bundle"):
			http.ServeFile(w, req, bundle)
		case strings.HasSuffix(req.URL.Path, "/review-evidence"):
			respond(w, f)
		case strings.HasSuffix(req.URL.Path, "/heartbeat"):
			respond(w, domain.HeartbeatResponse{LeaseUntil: time.Now().Add(time.Minute)})
		case strings.HasSuffix(req.URL.Path, "/complete"):
			mu.Lock()
			defer mu.Unlock()
			if err := json.NewDecoder(req.Body).Decode(&result); err != nil {
				t.Error(err)
			}
			respond(w, domain.Run{ID: "run_test", Generation: 7, State: result.Status, Quiescent: result.Quiescent})
		default:
			t.Errorf("unexpected path %s", req.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	r := testRunner(t, server)
	record := reviewFailureRecord(t, r, reviewFailureCase{schemaTool: "codex"}, base)
	a := record.Assignment
	a.Candidate.ID = "fixed"
	a.Candidate.Head = base.String()
	a.Candidate.SourceRunID = "source"
	a.Candidate.CheckRunID = "check"
	a.Candidate.CheckPlan = &domain.CheckPlan{Digest: "plan", Checks: []domain.Check{{Name: "fixed-check"}}}
	v := domain.FixedReviewEvidence{CandidateID: "fixed", Commit: base.String(), SourceHead: base.String(), CheckPlanDigest: "plan", ExpectedChecks: 1,
		Source:     &domain.ReviewRunEvidence{ID: "source", Head: base.String(), State: "succeeded", Quiescent: true, FinishedAt: &now},
		Validation: &domain.ReviewRunEvidence{ID: "check", Base: base.String(), State: "succeeded", Quiescent: true, FinishedAt: &now},
		Checks:     []domain.ReviewCheckEvidence{{Name: "fixed-check", Passed: true, OutputPreview: "short", PreviewIncomplete: true, StoredOutputSHA256: strings.Repeat("a", 64)}}}
	a.ReviewEvidence = &v
	record.Assignment = a
	f = domain.ReviewEvidenceFile{ReviewRunID: a.Run.ID, Generation: a.Run.Generation, Evidence: v}
	f.Evidence.Checks = append([]domain.ReviewCheckEvidence{}, v.Checks...)
	f.Evidence.Checks[0].OutputPreview = "short long EXPANDED_FIXTURE_SENTINEL"
	if err := writePrivateJSON(r.spoolPath(a.Run.ID), record); err != nil {
		t.Fatal(err)
	}
	fileName := ".coordica-review-evidence-" + reviewDigest(a.Run.ID)[:16] + ".json"
	r.execute = func(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
		if !strings.Contains(req.Prompt, fileName) || !strings.Contains(req.Prompt, "CENTER_FIXED_REVIEW_EVIDENCE") || !strings.Contains(req.Prompt, "has Git tree") ||
			strings.Join(req.AllowedTools, ",") != "Read,Glob,Grep" {
			t.Fatalf("real review launch missing scoped evidence or changed permission: file=%t receipt=%t tree=%t tools=%v", strings.Contains(req.Prompt, fileName), strings.Contains(req.Prompt, "CENTER_FIXED_REVIEW_EVIDENCE"), strings.Contains(req.Prompt, "has Git tree"), req.AllowedTools)
		}
		data, err := os.ReadFile(filepath.Join(req.WorkDir, fileName))
		if err != nil || !strings.Contains(string(data), "EXPANDED_FIXTURE_SENTINEL") {
			t.Fatal("expanded evidence inaccessible", err)
		}
		if mode == "prelaunch" {
			// The registry can fail resolving the local executable before it
			// emits a process-start event. No reviewer has access to the file.
			return agent.Result{ExitCode: -1}, errors.New("fixture executable unavailable before process launch")
		}
		if mode == "unknown" {
			return agent.Result{ExitCode: -1}, process.ErrTreeNotStopped
		}
		raw, _ := json.Marshal(domain.Review{Candidate: base.String(), Verdict: "approve", Summary: "Review fixture", Findings: []string{}})
		return agent.Result{TreeStopped: true, OutputText: string(raw)}, nil
	}
	r.perform(context.Background(), record, responseClock{Server: record.StartedAt, Sent: record.StartedAt, Received: record.StartedAt})
	mu.Lock()
	defer mu.Unlock()
	if mode == "unknown" {
		if result.Quiescent {
			t.Fatal("unknown process tree was marked stopped", result)
		}
		if _, err := os.Stat(filepath.Join(record.WorkDir, fileName)); err != nil {
			t.Fatal("sidecar removed before stop was known", err)
		}
		return
	}
	if mode == "prelaunch" {
		if result.Status != "failed" || result.Review != nil || !result.Quiescent {
			t.Fatal("prelaunch failure did not settle as stopped", result)
		}
	} else if result.Status != "succeeded" || result.Review == nil || result.Review.Verdict != "approve" || !result.Quiescent {
		t.Fatal("real review did not finish with clean tree", result)
	}
	if _, err := os.Stat(filepath.Join(record.WorkDir, fileName)); !os.IsNotExist(err) {
		t.Fatal("temporary review evidence retained", err)
	}
}
func TestExpandedReviewEvidenceNeverOverwritesOrDeletesChangedInput(t *testing.T) {
	dir := t.TempDir()
	f := domain.ReviewEvidenceFile{ReviewRunID: "run"}
	name := ".coordica-review-evidence-" + reviewDigest("run")[:16] + ".json"
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte("tracked collision"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeReviewEvidenceSidecar(dir, f); err == nil {
		t.Fatal("overwrote input")
	}
	if raw, _ := os.ReadFile(file); string(raw) != "tracked collision" {
		t.Fatal("input modified")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	s, err := writeReviewEvidenceSidecar(dir, f)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.remove(); err == nil {
		t.Fatal("modified evidence removed")
	}
	if raw, _ := os.ReadFile(file); string(raw) != "changed" {
		t.Fatal("modified file lost")
	}
}
