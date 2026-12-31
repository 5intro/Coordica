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

func TestLocalNodeDeliverySuiteOutputVerification(t *testing.T) {
	ctx := context.Background()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git unavailable")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	git := gitops.New(gitPath)
	for _, tc := range []struct {
		name, code     string
		paths          []string
		reviewMutation bool
		pass           bool
	}{
		{"suite-output", "import pathlib; pathlib.Path('suite.txt').write_text('ok')", []string{"suite.txt"}, false, true},
		{"legacy-omits-suite", "import pathlib; pathlib.Path('suite.txt').write_text('ok')", nil, false, false},
		{"undeclared", "import pathlib; pathlib.Path('other.txt').write_text('not allowed')", []string{"suite.txt"}, false, false},
		{"tracked-drift", "import pathlib; pathlib.Path('tracked.txt').write_text('changed')", []string{"tracked.txt"}, false, false},
		{"post-review-drift", "print('check passed')", []string{"suite.txt"}, true, false},
		{"invalid-pattern", "import pathlib; pathlib.Path('suite.txt').write_text('must not run')", []string{"../outside"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := filepath.Join(t.TempDir(), "workspace")
			if err := git.Init(ctx, repo, false); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			commit, err := git.CommitAll(ctx, repo, "synthetic", gitops.Identity{Name: "Fixture", Email: "fixture@example.invalid"})
			if err != nil {
				t.Fatal(err)
			}
			g := Grant{Spec: domain.PullRequestSpec{Head: string(commit)}, Checks: []domain.Check{{Name: "write", Command: python, Args: []string{"-B", "-c", tc.code}, TimeoutSeconds: 10}}, SuiteOutputPaths: tc.paths}
			// The stored receipt must detach the new authority slice too.
			if len(g.SuiteOutputPaths) > 0 {
				copy := cloneGrant(g)
				copy.SuiteOutputPaths[0] = "changed-by-test"
				if g.SuiteOutputPaths[0] == "changed-by-test" {
					t.Fatal("grant output slice alias")
				}
			}
			test := LocalTest(git, repo, func(context.Context, Grant) (bool, error) {
				if tc.reviewMutation {
					return true, os.WriteFile(filepath.Join(repo, "other.txt"), []byte("not allowed"), 0600)
				}
				return true, nil
			})
			e, err := test(ctx, g)
			if (err == nil) != tc.pass || (validEvidence(g, e)) != tc.pass {
				t.Fatal("incorrect output verification", e, err)
			}
			if tc.name == "invalid-pattern" {
				if _, e := os.Stat(filepath.Join(repo, "suite.txt")); !os.IsNotExist(e) {
					t.Fatal("invalid output authority ran check", e)
				}
			}
		})
	}
}
