package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/store"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

type materialHost struct {
	inspectionFixtureHost
	preview domain.PRInspectionFile
	reads   int
	onFinal func()
}

func (h *materialHost) ReadInspectedPR(_ context.Context, _ string, _ domain.PRInspectionSummary) (domain.PRInspectionSummary, domain.PRInspectionRound, error) {
	if h.onFinal != nil {
		h.onFinal()
	}
	return h.summary, h.round, h.readErr
}
func (h *materialHost) ReadInspectedPRFile(_ context.Context, _ string, s domain.PRInspectionSummary, p string, allow func(string) bool) (domain.PRInspectionFile, error) {
	h.reads++
	o := h.preview
	o.Path = p
	o.Head = s.Head
	o.Base = s.Base
	return o, nil
}
func TestPRInspectionMaterialExactPathsAndMetadata(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := Actor{ID: "owner", Role: "owner"}
	node := Actor{ID: "node", Role: "node", NodeID: "node"}
	p := domain.Project{ID: "project", Version: 1, PolicyVersion: 1, RepositoryURL: "https://github.com/owner/repo", ProtectedPaths: []string{"private/**"}}
	cfg := domain.PRInspectionConfig{ProjectID: p.ID, Version: 1, Enabled: true, RepositoryID: 42}
	s := domain.PRInspectionSummary{RepositoryID: 42, HeadRepositoryID: 42, Number: 1, Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), State: "open"}
	r := domain.PRInspectionRound{Head: s.Head, Base: s.Base, Source: "center", ChangedFiles: []string{"one.txt"}}
	c := domain.PRInspectionCard{ID: "pr_test", Version: 2, ProjectID: p.ID, Summary: s, LatestRound: &r}
	save := func() {
		t.Helper()
		if e := db.Update(ctx, func(tx *store.Tx) error {
			if e := tx.Put("project", "project", p); e != nil {
				return e
			}
			if e := tx.Put(prInspectionConfigKind, p.ID, cfg); e != nil {
				return e
			}
			return tx.Put(prInspectionCardKind, c.ID, c)
		}); e != nil {
			t.Fatal(e)
		}
	}
	save()
	source := "fixture content\n"
	hsh := sha1.New()
	fmt.Fprintf(hsh, "blob %d\x00%s", len(source), source)
	h := &materialHost{inspectionFixtureHost: inspectionFixtureHost{summary: s, round: r}, preview: domain.PRInspectionFile{Status: "added", DiffState: "complete", SourceState: "complete", Diff: "+fixture content", Source: source, SourceOID: hex.EncodeToString(hsh.Sum(nil))}}
	w := &PRInspection{Service: New(db, dir), Host: h}
	in := domain.PRMaterialRequest{ExpectedVersion: 2, Head: s.Head, Base: s.Base, Paths: []string{"one.txt"}}
	for _, tc := range []struct {
		a     Actor
		paths []string
	}{{node, in.Paths}, {a, []string{"one.txt", "private/x"}}, {a, []string{"one.txt", "one.txt"}}, {a, []string{"../one.txt"}}, {a, []string{"*.txt"}}, {a, []string{".env"}}, {a, []string{"missing.txt"}}} {
		q := in
		q.Paths = tc.paths
		if _, e = w.PrepareMaterial(ctx, tc.a, c.ID, q); e == nil {
			t.Fatal("unexpected authorization", tc.paths)
		}
	}
	if h.reads != 0 {
		t.Fatal("unauthorized access", h.reads)
	}
	o, e := w.PrepareMaterial(ctx, a, c.ID, in)
	if e != nil || !o.Complete || o.ID == "" || o.Entries[0].SourceSHA256 != materialDigest([]byte(source)) {
		t.Fatal(o, e)
	}
	o2, e := w.PrepareMaterial(ctx, a, c.ID, in)
	if e != nil || o2.ID != o.ID {
		t.Fatal("duplicate manifest", e, o2)
	}
	if e = db.View(ctx, func(tx *store.Tx) error {
		rows, e := store.List[domain.PRMaterialManifest](tx, prMaterialKind)
		if e != nil {
			return e
		}
		if len(rows) != 1 {
			t.Fatal(rows)
		}
		b, _ := json.Marshal(rows)
		if strings.Contains(string(b), "fixture content") {
			t.Fatal("raw material stored")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	h.preview.SourceState = "tree_incomplete"
	o, e = w.PrepareMaterial(ctx, a, c.ID, in)
	if e != nil || o.Complete || o.Entries[0].Failure != "incomplete_file_evidence" || o.Entries[0].SourceSHA256 != "" {
		t.Fatal(o, e)
	}
	h.preview.SourceState = "complete"
	h.preview.Source = "password=\"secret\""
	o, e = w.PrepareMaterial(ctx, a, c.ID, in)
	if e != nil || o.Complete || o.Entries[0].Failure != "sensitive_material_detected" {
		t.Fatal(o, e)
	}
	h.preview.Source = source
	h.preview.Status = "renamed"
	o, e = w.PrepareMaterial(ctx, a, c.ID, in)
	if e != nil || o.Complete || o.Entries[0].Failure != "change_type_unverified" {
		t.Fatal(o, e)
	}
	h.preview.Status = "added"
	h.summary.Head = strings.Repeat("c", 40)
	if _, e = w.PrepareMaterial(ctx, a, c.ID, in); e == nil {
		t.Fatal("remote stale pair accepted")
	}
	h.summary = s
	h.onFinal = func() { p.Version++; p.ProtectedPaths = append(p.ProtectedPaths, "one.txt"); save() }
	if _, e = w.PrepareMaterial(ctx, a, c.ID, in); e == nil {
		t.Fatal("late revoked scope")
	}
}
