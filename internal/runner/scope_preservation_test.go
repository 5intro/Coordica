package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/gitops"
)

func TestScopePreserveAndRestoreExactAuthorization(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	r := &Runner{config: Config{DataDir: data, NodeID: "node_1"}, git: gitops.New("git")}
	old := filepath.Join(data, "runs", "old", "工作区")
	if err := r.git.Init(ctx, old, false); err != nil {
		t.Fatal(err)
	}
	write := func(dir, name, body string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(old, "src/a.txt", "old")
	write(old, "src/deleted.txt", "delete")
	write(old, "other/file.txt", "protected")
	base, err := r.git.CommitAll(ctx, old, "base", gitops.Identity{Name: "Fixture", Email: "fixture@localhost"})
	if err != nil {
		t.Fatal(err)
	}
	write(old, "src/a.txt", "preserved edit")
	write(old, "src/new.bin", "\x00\x01")
	if err = os.Remove(filepath.Join(old, "src/deleted.txt")); err != nil {
		t.Fatal(err)
	}
	assignment := domain.Assignment{Run: domain.Run{ID: "run_old", NodeID: "node_1", TaskID: "task_1", Generation: 1, AuthorizationVersion: 2, Base: string(base)}, Task: domain.Task{ID: "task_1", AllowedPaths: []string{"src/**"}, AuthorizationVersion: 2}, Project: domain.Project{ProtectedPaths: []string{"other/**"}}}
	receipt, err := r.preserveScope(ctx, spool{Assignment: assignment, WorkDir: old})
	if err != nil || receipt.State != "preserved" || len(receipt.Changes) != 3 {
		t.Fatal("capture", receipt, err)
	}
	// Original worktree remains dirty; refusal is recoverable from private bytes.
	if got, err := os.ReadFile(filepath.Join(old, "src/a.txt")); err != nil || string(got) != "preserved edit" {
		t.Fatal("original modified")
	}
	next := filepath.Join(data, "runs", "new", "工作区")
	if err = r.git.Clone(ctx, old, next); err != nil {
		t.Fatal(err)
	}
	if err = r.git.Checkout(ctx, next, base); err != nil {
		t.Fatal(err)
	}
	continuation := &domain.ScopeContinuation{ScopeID: "scope_1", OriginalRunID: "run_old", OriginalGeneration: 1, Base: string(base), ManifestSHA256: receipt.ManifestSHA256, NodeID: "node_1", OriginalAuthorizationVersion: 2, AuthorizationVersion: 3, Preservation: receipt}
	assignment.Run.ID = "run_new"
	assignment.Run.Generation = 2
	assignment.Run.AuthorizationVersion = 3
	assignment.Task.AuthorizationVersion = 3
	assignment.Task.AllowedPaths = []string{"src/**", "other/new.txt"}
	t.Run("linked destination", func(t *testing.T) {
		alias := filepath.Join(data, "unrelated")
		if err := os.Link(filepath.Join(next, "src/deleted.txt"), alias); err != nil {
			t.Skip("hardlinks unavailable")
		}
		defer os.Remove(alias)
		if err := r.restoreScopePreservation(ctx, assignment, continuation, next); err == nil {
			t.Fatal("restored with linked deletion target")
		}
		if err := r.git.VerifyClean(ctx, next, base); err != nil {
			t.Fatal("failed validation wrote destination", err)
		}
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(filepath.Join(next, "src/a.txt"), alias); err != nil {
			t.Fatal(err)
		}
		if err := r.restoreScopePreservation(ctx, assignment, continuation, next); err == nil {
			t.Fatal("restored through hardlink")
		}
		if b, err := os.ReadFile(alias); err != nil || string(b) != "old" {
			t.Fatalf("restore wrote through hardlink before failing: %q, %v", b, err)
		}
		if err := r.git.VerifyClean(ctx, next, base); err != nil {
			t.Fatal("failed validation wrote destination", err)
		}
	})
	wrong := assignment
	wrong.Run.NodeID = "node_2"
	if err = r.restoreScopePreservation(ctx, wrong, continuation, next); err == nil {
		t.Fatal("wrong node restored")
	}
	if err = r.git.VerifyClean(ctx, next, base); err != nil {
		t.Fatal("failed validation wrote files")
	}
	if err = r.restoreScopePreservation(ctx, assignment, continuation, next); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(next, "src/a.txt")); err != nil || string(got) != "preserved edit" {
		t.Fatal("preserved edit lost")
	}
	if _, err = os.Stat(filepath.Join(next, "src/deleted.txt")); !os.IsNotExist(err) {
		t.Fatal("deleted path restored")
	}
	if got, err := os.ReadFile(filepath.Join(next, "other/file.txt")); err != nil || string(got) != "protected" {
		t.Fatal("unauthorized file changed")
	}
	// Tamper a preserved blob: exact manifest hash alone is insufficient.
	for _, ch := range receipt.Changes {
		if ch.SHA256 != "" {
			if err = os.WriteFile(filepath.Join(scopePreservationDir(data, "run_old"), ch.SHA256+".blob"), []byte("tampered"), 0600); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	another := filepath.Join(data, "runs", "again", "工作区")
	if err = r.git.Clone(ctx, old, another); err != nil {
		t.Fatal(err)
	}
	if err = r.git.Checkout(ctx, another, base); err != nil {
		t.Fatal(err)
	}
	if err = r.restoreScopePreservation(ctx, assignment, continuation, another); err == nil || !strings.Contains(err.Error(), "blob") {
		t.Fatal("tampered snapshot restored", err)
	}
	if err = r.git.VerifyClean(ctx, another, base); err != nil {
		t.Fatal("tampered restore wrote files")
	}
}
