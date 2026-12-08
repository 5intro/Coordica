package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
)

func TestClaimCloneDiagnosticKeepsGitDetailsPrivate(t *testing.T) {
	const (
		taskID        = "task_ready"
		nodeID        = "node_paired"
		privateDetail = "fatal: https://account:fixture-token@example.invalid/private.git /private/center/repository"
	)
	cause := &gitops.Error{Op: "clone", Kind: gitops.ErrGit, ExitCode: 128, Detail: privateDetail}
	for _, test := range []struct {
		name, pinnedNode string
		wantTask         bool
	}{
		{name: "pinned to requesting node", pinnedNode: nodeID, wantTask: true},
		{name: "ordinary dispatch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := claimCloneDiagnostic(cause, nodeID, domain.Task{ID: taskID, CodexPilotNodeID: test.pinnedNode})
			var problem *domain.Error
			if !errors.As(err, &problem) || problem.Code != "claim_repository_unavailable" {
				t.Fatalf("clone failure did not yield a safe problem: %v", err)
			}
			if !strings.Contains(problem.Message, nodeID) || !strings.Contains(problem.Message, "本次请求未新建 Run") ||
				!strings.Contains(problem.Message, "请联系 Owner") || strings.Contains(problem.Message, taskID) != test.wantTask {
				t.Fatalf("unexpected Runner guidance: %s", problem.Message)
			}
			log := err.Error()
			if !strings.Contains(log, taskID) || !strings.Contains(log, nodeID) {
				t.Fatalf("Center lost correlation: %q", log)
			}
			for _, private := range []string{"fixture-token", "/private/center", "private.git", "fatal:"} {
				if strings.Contains(log, private) || strings.Contains(problem.Message, private) {
					t.Fatal("clone diagnostics disclosed Git detail")
				}
			}
		})
	}
}

func TestClaimCloneDiagnosticPreservesUnclassifiedFailures(t *testing.T) {
	for _, cause := range []error{
		errors.New("repository record lookup failed"),
		&gitops.Error{Op: "fetch", Kind: gitops.ErrGit, ExitCode: 128},
		&gitops.Error{Op: "clone", Kind: gitops.ErrGit, ExitCode: -1},
		&gitops.Error{Op: "clone", Kind: gitops.ErrOutputLimit, ExitCode: 128},
		&gitops.Error{Op: "clone", Kind: errors.Join(gitops.ErrGit, context.Canceled), ExitCode: 128},
		&gitops.Error{Op: "clone", Kind: errors.Join(gitops.ErrGit, process.ErrTreeNotStopped), ExitCode: 128},
	} {
		if got := claimCloneDiagnostic(cause, "node_paired", domain.Task{}); got != cause {
			t.Errorf("unclassified failure was reinterpreted: %v", cause)
		}
	}
}
