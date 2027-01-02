package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"reflect"
	"testing"
)

func formalClaimRequest(readyRoles ...string) domain.ClaimRequest {
	req := domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), ExecutionPreflightVersion: domain.ExecutionPreflightVersion, ReviewContractVersion: domain.ReviewContractVersion, AssignmentContextVersion: domain.AssignmentContextVersion}
	for _, role := range readyRoles {
		req.ExecutionPreflights = append(req.ExecutionPreflights, domain.ExecutionPreflightReceipt{Tool: "codex", Role: role, Code: "ready", Ready: true, IsolationRead: true, IsolationWrite: role == "implement", IsolationReadOnly: role == "review"})
	}
	return req
}
func windowsFixtureNode(t *testing.T, s *Service, a Actor) {
	t.Helper()
	if e := s.DB.Update(context.Background(), func(tx *store.Tx) error {
		var n domain.Node
		if e := tx.Get("node", a.NodeID, &n); e != nil {
			return e
		}
		n.Platform = "windows/amd64"
		return tx.Put("node", n.ID, n)
	}); e != nil {
		t.Fatal(e)
	}
}

func TestWindowsFormalFailureCompletionKeepsFixedReviewAndRoleGate(t *testing.T) {
	ctx := context.Background()
	f := newITFixture(t)
	f.implement(t, "src/feature.txt")
	before := f.candidate(t)
	windowsFixtureNode(t, f.s, f.node)
	req := formalClaimRequest("implement", "review")
	if e := f.s.ReportNodePresence(ctx, f.node, req); e != nil {
		t.Fatal(e)
	}
	raw, e := f.s.Claim(ctx, f.node, "first-formal-review", req, string(f.b))
	a := itDecode[*domain.Assignment](t, raw, e)
	if a == nil || a.Run.Kind != "review" || a.Run.Tool != "codex" || a.Run.Base != before.Commit {
		t.Fatal("review not claimed", a)
	}
	complete := domain.CompleteRequest{Generation: a.Run.Generation, Status: domain.CompletionTerminalFailure, Quiescent: true, ElapsedSeconds: 1, ExecutionFailureCode: "windows_approval_policy_mismatch"}
	finished, e := f.s.Complete(ctx, f.node, "failed-formal-review", a.Run.ID, complete)
	got := itDecode[domain.Run](t, finished, e)
	if got.State != "failed" || !got.Quiescent || got.FailureKind != complete.ExecutionFailureCode {
		t.Fatal(got)
	}
	after := f.snapshot(t)
	task := after.Tasks[0]
	if task.HoldReason != "human_decision" || task.CurrentRunID != "" || task.Repairs != a.Task.Repairs || task.Retries != a.Task.Retries || task.AuthorizationVersion != a.Task.AuthorizationVersion || !reflect.DeepEqual(before, f.candidate(t)) {
		t.Fatal("failure changed candidate, authority or budget", task)
	}
	// Retry of exact completion is idempotent and doesn't reissue work.
	replay, e := f.s.Complete(ctx, f.node, "failed-formal-review", a.Run.ID, complete)
	if e != nil || itDecode[domain.Run](t, replay, nil).ID != got.ID {
		t.Fatal(e)
	}
	if e = f.s.ReportNodePresence(ctx, f.node, req); e != nil {
		t.Fatal(e)
	}
	// Passive formal ready and stale basic receipt are not proof of recovery.
	legacy := domain.NodeRuntimeReport{Identity: domain.NodeRuntimeIdentity{Platform: "windows-amd64"}, Formal: []domain.NodeFormalEvidence{{Role: "review", State: "verified", Code: "ready", ApprovalObservation: "matches"}}}
	if e = f.s.ReportNodeRuntime(ctx, f.node, legacy); e != nil {
		t.Fatal(e)
	}
	if e = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if e := tx.Get("node", f.node.NodeID, &n); e != nil {
			return e
		}
		if executionPreflightReady(n, "codex", "review") || !executionPreflightReady(n, "codex", "implement") {
			t.Fatal("role gate conflated", n)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "resume-without-formal-proof", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e == nil {
		t.Fatal("passive formal report cleared role hold")
	}
	if raw, e = f.s.Claim(ctx, f.node, "while-held", req, string(f.b)); e != nil || string(raw) != "null" {
		t.Fatal(string(raw), e)
	}
	if !reflect.DeepEqual(before, f.candidate(t)) {
		t.Fatal("candidate modified while blocked")
	}
	// A diagnostic that never verified the actual disputed approval policy
	// does not qualify even if the probe reports command success.
	zero := 0
	report := domain.NodeRuntimeReport{Identity: legacy.Identity, FormalHistory: []domain.NodeFormalHistory{{
		Role: "review",
		LastDiagnostic: &domain.NodeFormalObservation{
			Source: "diagnostic", Stage: "formal_verification", EvidenceSource: "formal_probe", Code: "ready",
			ObservedAt: f.s.Now(), RecoveryRunID: got.ID, ProcessExit: &zero, TreeStopped: true,
			CommandVerified: true, Ready: true, ApprovalObservation: "not_reported",
		},
	}}}
	if e = f.s.ReportNodeRuntime(ctx, f.node, report); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "unverified-policy", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e == nil {
		t.Fatal("policy mismatch cleared by unverified approval")
	}
	// Exact successful diagnostic arrives, but the still-cached positive
	// basic sample was sent before any pending presence.
	report.FormalHistory[0].LastDiagnostic.ObservedAt = f.s.Now()
	report.FormalHistory[0].LastDiagnostic.ApprovalObservation = "matches"
	if e = f.s.ReportNodeRuntime(ctx, f.node, report); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "without-pending", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e == nil {
		t.Fatal("formal proof alone cleared pending role sample")
	}
	// A newer failed diagnostic supersedes the queued positive proof. A
	// late repeat of the old packet must not revive it.
	oldProof := *report.FormalHistory[0].LastDiagnostic
	report.FormalHistory[0].LastDiagnostic = &domain.NodeFormalObservation{Source: "diagnostic", Stage: "formal_verification", EvidenceSource: "formal_probe", Code: "formal_command_unverified", ObservedAt: f.s.Now(), TreeStopped: true}
	if e = f.s.ReportNodeRuntime(ctx, f.node, report); e != nil {
		t.Fatal(e)
	}
	report.FormalHistory[0].LastDiagnostic = &oldProof
	if e = f.s.ReportNodeRuntime(ctx, f.node, report); e != nil {
		t.Fatal(e)
	}
	if e = f.s.ReportNodePresence(ctx, f.node, formalClaimRequest("implement")); e != nil {
		t.Fatal(e)
	}
	if e = f.s.ReportNodePresence(ctx, f.node, formalClaimRequest("review")); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "stale-proof", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e == nil {
		t.Fatal("newer failed diagnostic overwritten by old proof")
	}
	// Re-probe explicitly and publish a new pending receipt.
	if e = f.s.ReportNodePresence(ctx, f.node, formalClaimRequest("implement")); e != nil {
		t.Fatal(e)
	}
	report.FormalHistory[0].LastDiagnostic.ObservedAt = f.s.Now()
	if e = f.s.ReportNodeRuntime(ctx, f.node, report); e != nil {
		t.Fatal(e)
	}
	// A fresh but merely declared ready receipt lacks the isolation proof.
	shallow := formalClaimRequest("review")
	shallow.ExecutionPreflights[0].IsolationRead = false
	shallow.ExecutionPreflights[0].IsolationReadOnly = false
	if e = f.s.ReportNodePresence(ctx, f.node, shallow); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "shallow", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e == nil {
		t.Fatal("shallow ready receipt cleared formal hold")
	}
	reviewOnly := formalClaimRequest("review")
	if e = f.s.ReportNodePresence(ctx, f.node, reviewOnly); e != nil {
		t.Fatal(e)
	}
	// Recover only the role that failed; the implement role is unavailable,
	// but the exact old fixed candidate can be reviewed after Owner resume.
	if e = f.s.DB.View(ctx, func(tx *store.Tx) error {
		var n domain.Node
		if e := tx.Get("node", f.node.NodeID, &n); e != nil {
			return e
		}
		if !executionPreflightReady(n, "codex", "review") || executionPreflightReady(n, "codex", "implement") {
			t.Fatal("role recovery conflated unrelated implementation", n)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	resumedRaw, e := f.s.TaskAction(ctx, f.owner, "owner-resume-formal", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version})
	resumed := itDecode[domain.Task](t, resumedRaw, e)
	if resumed.AuthorizationVersion != task.AuthorizationVersion || resumed.Retries != task.Retries || resumed.Repairs != task.Repairs || resumed.CurrentCandidateID != before.ID {
		t.Fatal("formal recovery changed original authority/counters", resumed)
	}
	pairRaw, e := f.s.CreatePairing(ctx, f.owner, "pair-other", "other")
	pair := itDecode[map[string]string](t, pairRaw, e)
	reg, e := f.s.Register(ctx, domain.RegisterRequest{Code: pair["code"], Name: "other", Platform: "test", Capacity: 2})
	if e != nil {
		t.Fatal(e)
	}
	other, e := f.s.Authenticate(ctx, reg.Token)
	if e != nil {
		t.Fatal(e)
	}
	if raw, e = f.s.Claim(ctx, other, "not-original-reviewer", domain.ClaimRequest{Capabilities: recoveryCapabilities("codex"), ReviewContractVersion: domain.ReviewContractVersion, AssignmentContextVersion: domain.AssignmentContextVersion}, string(f.b)); e != nil || string(raw) != "null" {
		t.Fatal("foreign host stole fixed review", string(raw), e)
	}
	raw, e = f.s.Claim(ctx, f.node, "retry-original-review", reviewOnly, string(f.b))
	next := itDecode[*domain.Assignment](t, raw, e)
	if next == nil || next.Run.Kind != "review" || next.Run.NodeID != got.NodeID || next.Run.Base != before.Commit || next.Run.CandidateID != before.ID || next.Run.Generation != got.Generation+1 {
		t.Fatal("original fixed review could not recover", next)
	}
	if len(f.snapshot(t).Runs) != 4 { // original implementation, validation, old review, new review
		t.Fatal("unexpected run count", len(f.snapshot(t).Runs))
	}
}

func TestWindowsFormalFailureCodesAreFiniteAndScoped(t *testing.T) {
	for _, code := range []string{"windows_helper_canceled", "windows_helper_init_failed", "windows_helper_timeout", "windows_command_not_started", "windows_approval_policy_mismatch"} {
		if !validExecutionFailureCode(code) || !windowsFormalFailureCode(code) {
			t.Fatal("valid formal failure rejected", code)
		}
	}
	for _, code := range []string{"ready", "formal_execution_timeout", "formal_command_failed", "formal_execution_canceled", "arbitrary"} {
		if validExecutionFailureCode(code) || windowsFormalFailureCode(code) {
			t.Fatal("unsupported failure accepted", code)
		}
	}
}

func TestWindowsFormalUnknownStopCannotResumeOrSwitchHost(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	windowsFixtureNode(t, f.s, f.node)
	other := f.recoveryNode(t, "other", 2)
	req := formalClaimRequest("implement", "review")
	if e := f.s.ReportNodePresence(ctx, f.node, req); e != nil {
		t.Fatal(e)
	}
	data, e := f.s.Claim(ctx, f.node, "formal-unknown", req, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	a := itDecode[*domain.Assignment](t, data, e)
	if a == nil {
		t.Fatal("missing claim")
	}
	data, e = f.s.Complete(ctx, f.node, "unknown-stop", a.Run.ID, domain.CompleteRequest{Generation: a.Run.Generation, Status: domain.CompletionTerminalFailure, Quiescent: false, ExecutionFailureCode: "windows_helper_timeout"})
	r := itDecode[domain.Run](t, data, e)
	if r.State != "lost" || r.Quiescent || r.FailureKind != "windows_helper_timeout" {
		t.Fatal(r)
	}
	task := f.snapshot(t).Tasks[0]
	if task.Retries != a.Task.Retries || task.Repairs != a.Task.Repairs || task.AuthorizationVersion != a.Task.AuthorizationVersion {
		t.Fatal("unknown stop changed code counters", task)
	}
	if _, e = f.s.TaskAction(ctx, f.owner, "resume-unknown", task.ID, "resume", domain.VersionRequest{ExpectedVersion: task.Version}); e == nil {
		t.Fatal("unknown stop resumed")
	}
	if got := f.recoveryClaim(t, other, "foreign-unknown", recoveryCapabilities("codex")); got != nil {
		t.Fatal("other host stole unknown run")
	}
	if len(f.snapshot(t).Runs) != 1 {
		t.Fatal("duplicate run")
	}
}
