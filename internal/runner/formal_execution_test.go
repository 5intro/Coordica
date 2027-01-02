package runner

import (
	"coordica/internal/agent"
	"coordica/internal/domain"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFormalExecutionHoldSurvivesBasicProbeAndOriginalRole(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.windowsPreflight = true
	run := domain.Run{Tool: "codex", Kind: "implement", Model: "gpt-6.1-sol"}
	if err := r.rememberFormalFailure(run, &agent.ExecutionPreflightError{Code: "windows_helper_init_failed", TreeStopped: true}); err != nil {
		t.Fatal(err)
	}
	restored, err := New(r.config)
	if err != nil {
		t.Fatal(err)
	}
	restored.windowsPreflight = true
	caps := []domain.Capability{{Tool: "codex", Available: true, Review: true}}
	for _, target := range restored.preflightTargets(caps) {
		receipt := domain.ExecutionPreflightReceipt{Tool: target.tool, Role: target.role, Ready: true, Code: "ready", IsolationRead: true}
		restored.preflightCache[target.key] = cachedExecutionPreflight{receipt: receipt, expires: time.Now().Add(time.Minute)}
	}
	result := restored.collectExecutionPreflights(t.Context(), caps, false)
	if len(result) != 2 || result[0].Ready || !result[0].IsolationRead || !result[1].Ready {
		t.Fatalf("role-specific refusal lost: %+v", result)
	}
	if hold, ok := restored.formalHold("implement"); !ok || hold.Code != "windows_helper_init_failed" || hold.Model != run.Model {
		t.Fatal(hold)
	}
}

func TestFormalRecoveryRequiresPolicyEvidenceAfterActualMismatch(t *testing.T) {
	prior := formalExecutionHold{Code: "windows_approval_policy_mismatch"}
	good := agent.FormalExecutionReport{Ready: true, CommandVerified: true, TreeStopped: true, Code: "ready", ApprovalObservation: "not_reported"}
	result := preserveApprovalMismatch(prior, true, good)
	if result.Ready || result.Code != "formal_approval_unverified" || !result.CommandVerified {
		t.Fatal(result)
	}
	good.ApprovalObservation = "matches"
	if result = preserveApprovalMismatch(prior, true, good); !result.Ready {
		t.Fatal(result)
	}
	good.ApprovalObservation = "not_reported"
	if result = preserveApprovalMismatch(formalExecutionHold{Code: "windows_helper_init_failed"}, true, good); !result.Ready {
		t.Fatal(result)
	}
}

func TestFormalPolicyMismatchSurvivesAnInterveningFailure(t *testing.T) {
	original := formalExecutionHold{Code: "windows_approval_policy_mismatch", Model: "model-a", Effort: "high"}
	next := formalExecutionHold{Code: "windows_helper_init_failed", Model: "model-b", Effort: "low"}
	if held := retainStrongestFormalHold(original, true, next); held != original {
		t.Fatal(held)
	}
	if held := retainStrongestFormalHold(original, false, next); held != next {
		t.Fatal(held)
	}
	good := agent.FormalExecutionReport{Ready: true, CommandVerified: true, TreeStopped: true, Code: "ready", ApprovalObservation: "not_reported"}
	if got := preserveApprovalMismatch(retainStrongestFormalHold(original, true, next), true, good); got.Ready {
		t.Fatal(got)
	}
}
