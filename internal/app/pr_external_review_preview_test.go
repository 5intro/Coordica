package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestExternalPRReviewPreviewNeverCreatesExecutionAuthority(t *testing.T) {
	ctx := context.Background()
	db, e := store.Open(filepath.Join(t.TempDir(), "pr.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := New(db, t.TempDir())
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	p := domain.Project{ID: "project", RepositoryURL: "https://github.com/owner/repo", TargetBranch: "main", Version: 1, PolicyVersion: 1,
		Checks: []domain.Check{{Name: "test", Command: "go", Args: []string{"test"}, TimeoutSeconds: 60}}, ProtectedPaths: []string{"deployment/**"}}
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	card := domain.PRInspectionCard{ID: prCardID(p.ID, 42, 9), ProjectID: p.ID, Version: 1,
		Summary:     domain.PRInspectionSummary{RepositoryID: 42, HeadRepositoryID: 42, Number: 9, Head: head, Base: base, State: "open", BaseBranch: "main", AuthorID: 8},
		Binding:     &domain.PRInspectionBinding{NodeID: "node_developer"},
		LatestRound: &domain.PRInspectionRound{Source: "center", Head: head, Base: base, ObservedAt: now, ChangedFiles: []string{"src/hello.go"}},
	}
	reviewer := domain.Node{ID: "node_reviewer", Version: 1, Platform: "linux/amd64", Capacity: 1, LastSeen: now, Capabilities: []domain.Capability{{Tool: "dsh", Available: true, Structured: true, Cancel: true, Review: true, ReadOnly: true}}}
	put := func() {
		t.Helper()
		if e := db.Update(ctx, func(tx *store.Tx) error {
			for _, x := range []struct {
				k, id string
				v     any
			}{
				{"project", "project", p},
				{prInspectionConfigKind, p.ID, domain.PRInspectionConfig{ProjectID: p.ID, RepositoryID: 42, Repository: "owner/repo", Enabled: true}},
				{prInspectionCardKind, card.ID, card}, {"node", "node_developer", domain.Node{ID: "node_developer"}}, {"node", reviewer.ID, reviewer},
			} {
				if e := tx.Put(x.k, x.id, x.v); e != nil {
					return e
				}
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	put()
	seedReadyBaseline(t, s)
	ownerActor := Actor{ID: "owner", Role: "owner"}
	in := domain.PRExternalReviewPreviewRequest{ExpectedCardVersion: 1, ExpectedRepositoryID: 42, ExpectedHeadRepositoryID: 42, Head: head, Base: base, ReviewNodeID: reviewer.ID, Tool: "dsh"}
	w := &PRInspection{Service: s}
	preview := func() domain.PRExternalReviewPreview {
		t.Helper()
		out, e := w.ExternalReviewPreview(ctx, ownerActor, card.ID, in)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	requireReason := func(out domain.PRExternalReviewPreview, reason string) {
		t.Helper()
		if !slices.Contains(out.Reasons, reason) {
			t.Fatalf("missing %s: %+v", reason, out)
		}
	}
	x := preview()
	if !x.CurrentObservation || !x.ReviewRoleObserved || x.Executable || x.MaterialVerified || x.IndependentIdentityVerified ||
		!slices.Equal(x.Material.AllowedFileCandidates, []string{"src/hello.go"}) {
		t.Fatal(x)
	}
	for _, reason := range []string{"independent_execution_identity_unverified", "fixed_read_only_material_unverified", "explicit_review_authorization_missing"} {
		requireReason(x, reason)
	}
	if _, e := w.ExternalReviewPreview(ctx, Actor{ID: reviewer.ID, Role: "node", NodeID: reviewer.ID}, card.ID, in); e == nil {
		t.Fatal("node could access owner review plan")
	}
	bad := in
	bad.ExpectedCardVersion++
	if _, e := w.ExternalReviewPreview(ctx, ownerActor, card.ID, bad); e == nil {
		t.Fatal("stale card accepted")
	}
	bad = in
	bad.Head = strings.Repeat("c", 40)
	if _, e := w.ExternalReviewPreview(ctx, ownerActor, card.ID, bad); e == nil {
		t.Fatal("head substitution accepted")
	}
	bad = in
	bad.ExpectedRepositoryID++
	if _, e := w.ExternalReviewPreview(ctx, ownerActor, card.ID, bad); e == nil {
		t.Fatal("repository substitution accepted")
	}
	card.Summary.HeadRepositoryID = 43
	in.ExpectedHeadRepositoryID = 43
	card.Summary.Draft = true
	card.Binding.TaskID = "task_real"
	card.Binding.NodeID = reviewer.ID
	card.Summary.BaseBranch = "other"
	card.LatestRound.ChangedFiles = append(card.LatestRound.ChangedFiles, "deployment/secret.yaml", ".env", "src/*.go", "src/hello.go")
	reviewer.Capabilities[0].ReadOnly = false
	put()
	x = preview()
	for _, reason := range []string{"fork_snapshot_unsupported", "draft_requires_explicit_review", "existing_task_requires_candidate_review", "same_node_self_check_only", "target_branch_mismatch", "changed_files_outside_review_material_scope", "review_role_not_ready"} {
		requireReason(x, reason)
	}
	if x.Executable || x.Material.ExcludedFileCount != 4 || !slices.Equal(x.Material.AllowedFileCandidates, []string{"src/hello.go"}) {
		t.Fatal(x)
	}
	in.IncludeDraft = true
	x = preview()
	if slices.Contains(x.Reasons, "draft_requires_explicit_review") {
		t.Fatal(x)
	}
	now = now.Add(6 * time.Minute)
	x = preview()
	requireReason(x, "reviewer_offline")
	requireReason(x, "current_center_observation_unavailable")
	if len(x.Material.AllowedFileCandidates) != 0 {
		t.Fatal("stale list leaked")
	}
	if e = db.View(ctx, func(tx *store.Tx) error {
		for _, kind := range []string{"task", "run", "candidate", "publication_intent"} {
			rows, e := store.List[map[string]any](tx, kind)
			if e != nil {
				return e
			}
			if len(rows) != 0 {
				t.Fatalf("preview mutated %s", kind)
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
