package nodedelivery

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

func TestLocalNodeDeliveryChecksActualGitCandidate(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git unavailable")
	}
	dir := filepath.Join(t.TempDir(), "节点 工作区")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitPath, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	if err = os.WriteFile(filepath.Join(dir, "file.txt"), []byte("candidate"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "file.txt")
	git("-c", "user.name=fixture", "-c", "user.email=fixture@localhost", "commit", "-m", "fixture")
	head := git("rev-parse", "HEAD")
	g := Grant{Spec: domain.PullRequestSpec{Head: head}, Checks: []domain.Check{{Name: "read", Command: gitPath, Args: []string{"rev-parse", "--verify", "HEAD"}, TimeoutSeconds: 10}}}
	tested := LocalTest(gitops.New(gitPath), dir, func(context.Context, Grant) (bool, error) { return true, nil })
	e, err := tested(context.Background(), g)
	if err != nil || !validEvidence(g, e) {
		t.Fatal("valid candidate failed", err, e)
	}
	g.Checks[0].Args = []string{"rev-parse", "--verify", "missing-ref"}
	if _, err = tested(context.Background(), g); err == nil {
		t.Fatal("failed check not detected")
	}
	g.Checks[0].Args = []string{"rev-parse", "--verify", "HEAD"}
	if err = os.WriteFile(filepath.Join(dir, "file.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = tested(context.Background(), g); err == nil {
		t.Fatal("modified candidate accepted")
	}
}
