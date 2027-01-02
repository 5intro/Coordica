package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"path/filepath"
	"strings"
	"testing"
)

type previewHost struct {
	inspectionFixtureHost
	onRead func()
	calls  int
}

func (h *previewHost) ReadInspectedPRFile(_ context.Context, _ string, s domain.PRInspectionSummary, p string, allow func(string) bool) (domain.PRInspectionFile, error) {
	h.calls++
	if h.onRead != nil {
		h.onRead()
	}
	return domain.PRInspectionFile{Head: s.Head, Base: s.Base, Path: p, DiffState: "complete", Diff: "+password=\"fixture-secret\"\n+ghp_abcdefghijklmnop", SourceState: "complete", Source: "-----BEGIN PRIVATE KEY-----\nsecret-line\n-----END PRIVATE KEY-----\n"}, nil
}
func TestPRInspectionFileOwnerScopeRedactionAndRecheck(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	svc := New(db, dir)
	a := Actor{ID: "owner", Role: "owner"}
	node := Actor{ID: "runner", NodeID: "runner", Role: "node"}
	p := domain.Project{ID: "project", Version: 1, RepositoryURL: "https://github.com/owner/repo", ProtectedPaths: []string{"private/**"}}
	cfg := domain.PRInspectionConfig{ProjectID: p.ID, Version: 1, Enabled: true, RepositoryID: 42}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	card := domain.PRInspectionCard{ID: "pr_test", Version: 2, ProjectID: p.ID, Summary: domain.PRInspectionSummary{RepositoryID: 42, Number: 1, Head: head, Base: base}, LatestRound: &domain.PRInspectionRound{Head: head, Base: base, Source: "center", ChangedFiles: []string{"one.txt", "private/x", ".env"}}}
	if e = db.Update(ctx, func(tx *store.Tx) error {
		if e := tx.Put("project", "project", p); e != nil {
			return e
		}
		if e := tx.Put(prInspectionConfigKind, p.ID, cfg); e != nil {
			return e
		}
		return tx.Put(prInspectionCardKind, card.ID, card)
	}); e != nil {
		t.Fatal(e)
	}
	h := &previewHost{}
	w := &PRInspection{Service: svc, Host: h}
	for _, tc := range []struct {
		actor      Actor
		name, head string
		version    int64
	}{{node, "one.txt", head, 2}, {a, "private/x", head, 2}, {a, ".env", head, 2}, {a, "unobserved.txt", head, 2}, {a, "one.txt", base, 2}, {a, "one.txt", head, 1}} {
		if _, e := w.FilePreview(ctx, tc.actor, card.ID, tc.name, tc.head, base, tc.version); e == nil {
			t.Fatal("unauthorized preview", tc)
		}
	}
	if h.calls != 0 {
		t.Fatal("unauthorized remote access", h.calls)
	}
	out, e := w.FilePreview(ctx, a, card.ID, "one.txt", head, base, 2)
	if e != nil || !out.DiffRedacted || !out.SourceRedacted || strings.Contains(out.Diff, "fixture-secret") || strings.Contains(out.Diff, "ghp_") || strings.Contains(out.Source, "secret-line") {
		t.Fatal(e, out)
	}
	h.onRead = func() {
		if e := db.Update(ctx, func(tx *store.Tx) error {
			p.Version++
			p.ProtectedPaths = append(p.ProtectedPaths, "one.txt")
			return tx.Put("project", "project", p)
		}); e != nil {
			t.Fatal(e)
		}
	}
	out, e = w.FilePreview(ctx, a, card.ID, "one.txt", head, base, 2)
	if e == nil || out.Diff != "" || out.Source != "" {
		t.Fatal("stale scope disclosed", e, out)
	}
}
