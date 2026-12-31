package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScopePreviewFixedPathsNewLiteralSharedAndDependencies(t *testing.T) {
	g := gitClient(t)
	repo, _ := newRepo(t, g)
	writeFile(t, repo, "internal/foo/logic.go", "package foo\nimport \"example.org/demo/internal/bar\"\n")
	writeFile(t, repo, "internal/bar/router.go", "package bar\n")
	writeFile(t, repo, "go.mod", "module example.org/demo\n")
	writeFile(t, repo, "api/schema.json", "{}")
	writeFile(t, repo, "db/migrations/01.sql", "-- schema")
	base := commit(t, g, repo, "modules")
	// Current uncommitted files do not enter the fixed source preview.
	writeFile(t, repo, "internal/foo/later.go", "package foo")
	preview, err := g.PreviewScope(context.Background(), repo, base, []string{"internal/**", "api/schema.json", "db/migrations/new.sql", "internal/foo/new.go", "internal/foo/*.go", ".env"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(preview.Paths, "\n")
	for _, name := range []string{"internal/foo/new.go", "db/migrations/new.sql", "internal/bar/router.go"} {
		if !strings.Contains(all, name) {
			t.Fatal("missing", name)
		}
	}
	if strings.Contains(all, "later.go") || strings.Contains(all, ".env") {
		t.Fatal("preview used mutable or sensitive path")
	}
	kinds := map[string]bool{}
	for _, w := range preview.Warnings {
		kinds[w.Kind] = true
	}
	for _, k := range []string{"cross_module", "cross_module_dependency", "shared_route", "shared_contract", "shared_migration", "sensitive", "syntax", "new_file"} {
		if !kinds[k] {
			t.Fatalf("missing %s: %+v", k, preview.Warnings)
		}
	}
}

func TestScopeCaptureKeepsAuthorizedDirtyBytesAndOmitsForbidden(t *testing.T) {
	g := gitClient(t)
	repo, base := newRepo(t, g)
	writeFile(t, repo, "src/main.txt", "authorized")
	if err := os.Remove(filepath.Join(repo, "src/delete.txt")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "src/new.bin", "\x00\x01")
	writeFile(t, repo, "cache/private.txt", "outside-secret")
	writeFile(t, repo, "src/.env", "secret")
	before, err := g.Head(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := g.CaptureScopeChanges(context.Background(), repo, base, []string{"src/**"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(captured.Changes) != 3 || captured.OmittedCount < 2 {
		t.Fatalf("wrong captured manifest %+v", captured)
	}
	for _, ch := range captured.Changes {
		if ScopeSensitivePath(ch.Path) || strings.Contains(string(ch.Data), "secret") {
			t.Fatal("private material copied")
		}
	}
	after, err := g.Head(context.Background(), repo)
	if err != nil || after != before {
		t.Fatal("capture advanced HEAD", err)
	}
	if b, err := os.ReadFile(filepath.Join(repo, "src/main.txt")); err != nil || string(b) != "authorized" {
		t.Fatal("capture modified worktree")
	}
}

func TestScopeCaptureRefusesHardlinkAndSymlink(t *testing.T) {
	g := gitClient(t)
	repo, base := newRepo(t, g)
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("external private exact"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(repo, "src/hard.txt")); err != nil {
		t.Skip("hardlinks unavailable")
	}
	if err := os.Symlink(outside, filepath.Join(repo, "src/link.txt")); err != nil {
		t.Log("symlink unavailable")
	}
	captured, err := g.CaptureScopeChanges(context.Background(), repo, base, []string{"src/**"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(captured.Changes) != 0 || captured.OmittedCount == 0 {
		t.Fatal("linked input captured", captured)
	}
}

func TestScopeCaptureRefusesDistinctStagedAndWorkingVersions(t *testing.T) {
	g := gitClient(t)
	repo, base := newRepo(t, g)
	writeFile(t, repo, "src/main.txt", "staged content")
	mustRun(t, g, repo, "add", "--", "src/main.txt")
	writeFile(t, repo, "src/main.txt", "different working content")
	capture, err := g.CaptureScopeChanges(context.Background(), repo, base, []string{"src/**"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(capture.Changes) != 1 || capture.OmittedCount == 0 {
		t.Fatal("distinct index state falsely complete", capture)
	}
	if string(mustRun(t, g, repo, "show", ":src/main.txt")) != "staged content" {
		t.Fatal("original index changed")
	}
}

func TestScopeCaptureStagedAdditionMissingFromWorktree(t *testing.T) {
	g := gitClient(t)
	repo, base := newRepo(t, g)
	const name = "src/new.txt"
	writeFile(t, repo, name, "staged only")
	mustRun(t, g, repo, "add", "--", name)
	if err := os.Remove(filepath.Join(repo, name)); err != nil {
		t.Fatal(err)
	}
	cap, err := g.CaptureScopeChanges(context.Background(), repo, base, []string{"src/**"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(mustRun(t, g, repo, "show", ":"+name)) != "staged only" {
		t.Fatal("original staged content lost")
	}
	if cap.OmittedCount != 1 || len(cap.Changes) != 0 {
		t.Fatalf("staged-only addition missing from worktree must make capture partial: %+v", cap)
	}
}

func TestScopeCaptureDetectsTrackedProtectedDriftWithoutCopyingBytes(t *testing.T) {
	g := gitClient(t)
	repo, _ := newRepo(t, g)
	const name = "deploy/start"
	writeFile(t, repo, name, "original")
	base := commit(t, g, repo, "tracked deployment")
	writeFile(t, repo, "src/main.txt", "expected")
	check := func(wantOmitted int) {
		t.Helper()
		c, err := g.CaptureScopeChanges(context.Background(), repo, base, []string{"src/**"}, []string{"deploy/**"})
		if err != nil || len(c.Changes) != 1 || c.Changes[0].Path != "src/main.txt" || string(c.Changes[0].Data) != "expected" {
			t.Fatal("protected bytes copied or authorized bytes missing", err)
		}
		if c.OmittedCount != wantOmitted {
			t.Fatalf("omitted=%d, want %d", c.OmittedCount, wantOmitted)
		}
	}
	check(0)
	writeFile(t, repo, name, "modified")
	file := filepath.Join(repo, name)
	past := time.Unix(1700000000, 0)
	if err := os.Chtimes(file, past, past); err != nil {
		t.Fatal(err)
	}
	check(1)
	mustRun(t, g, repo, "add", "--", name)
	check(1)
	mustRun(t, g, repo, "restore", "--source=HEAD", "--staged", "--worktree", "--", name)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../src/main.txt", file); err == nil {
		check(1)
	}
}
