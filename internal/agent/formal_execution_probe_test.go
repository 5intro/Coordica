package agent

import (
	"testing"
)

func TestFormalExecutionProbeRequiresCommandAndActualFiles(t *testing.T) {
	for _, tc := range []struct{ mode, role, code string }{
		{"normal", "implement", "ready"},
		{"normal", "review", "ready"},
		{"no-write", "implement", "windows_sandbox_write_failed"},
		{"no-command", "review", "formal_command_unverified"},
		{"helper-then-generic", "implement", "windows_helper_init_failed"},
	} {
		t.Run(tc.mode+"-"+tc.role, func(t *testing.T) {
			t.Setenv("AGENT_TEST_FORMAL_PROBE", tc.mode)
			req := fixtureRequest(t, "codex", "unused")
			req.Role = tc.role
			sample, err := createWindowsSandboxSample(req.WorkDir)
			if err != nil {
				t.Fatal(err)
			}
			result := DefaultRegistry().diagnoseFormalSample(t.Context(), req, sample, nil)
			if tc.mode == "helper-then-generic" {
				if result.ExecutionEvidence == nil || result.ExecutionEvidence.Code != "windows_helper_init_failed" || result.ExecutionEvidence.InternalExit == nil || *result.ExecutionEvidence.InternalExit != -1 || result.ProcessExit != 0 {
					t.Fatalf("formal diagnostic lost helper evidence %+v", result)
				}
			}
			if result.Code != tc.code || result.Ready != (tc.code == "ready") || !result.TreeStopped || result.ApprovalObservation != "not_reported" {
				t.Fatalf("formal probe did not distinguish real evidence: %+v", result)
			}
		})
	}
}
