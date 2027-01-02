package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// ExternalReviewPreview is intentionally read-only. Ordinary member PRs have
// no trustworthy task/run origin, and a binding to a different machine does
// not establish an independently authenticated execution principal. Do not
// route these through candidateAuthority or use repository input as commands.
func (w *PRInspection) ExternalReviewPreview(ctx context.Context, a Actor, id string, in domain.PRExternalReviewPreviewRequest) (domain.PRExternalReviewPreview, error) {
	out := domain.PRExternalReviewPreview{Mode: "preview_only", Reasons: []string{}, ReviewNodeID: in.ReviewNodeID, Tool: in.Tool,
		Material: domain.PRExternalReviewMaterialPlan{AllowedFileCandidates: []string{}, RequiredProofs: []string{
			"fresh_repository_and_pr_identity", "verified_independent_execution_principal", "fixed_base_and_head_tree",
			"bounded_complete_diff_including_rename_sources", "safe_regular_blob_identity_size_and_digest",
			"isolated_read_only_material_manifest", "explicit_versioned_review_authorization",
		}}}
	if e := owner(a); e != nil {
		return out, e
	}
	if !domain.ChatIdentifier.MatchString(id) || in.ExpectedCardVersion <= 0 || in.ExpectedRepositoryID <= 0 ||
		in.ExpectedHeadRepositoryID <= 0 || !domain.ChatIdentifier.MatchString(in.ReviewNodeID) ||
		domain.ValidateToolID(in.Tool) != nil || !externalReviewOID(in.Head) || !externalReviewOID(in.Base) ||
		len(in.Head) != len(in.Base) || in.Head == in.Base {
		return out, domain.Fail("invalid_input", "请选择固定 PR 版本、仓库身份与复核节点及工具")
	}
	add := func(code string) { out.Reasons = append(out.Reasons, code) }
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		var card domain.PRInspectionCard
		if e = tx.Get(prInspectionCardKind, id, &card); e != nil {
			return e
		}
		repo, e := domain.GitHubRepository(p.RepositoryURL)
		if e != nil || cfg.ProjectID != p.ID || cfg.RepositoryID <= 0 || !strings.EqualFold(cfg.Repository, repo) ||
			card.ProjectID != p.ID || card.Summary.RepositoryID != cfg.RepositoryID ||
			card.ID != id || id != prCardID(p.ID, cfg.RepositoryID, card.Summary.Number) {
			return domain.ErrNotFound
		}
		s := card.Summary
		if e = version(card.Version, in.ExpectedCardVersion); e != nil {
			return e
		}
		if s.RepositoryID != in.ExpectedRepositoryID || s.HeadRepositoryID != in.ExpectedHeadRepositoryID || s.Head != in.Head || s.Base != in.Base {
			return domain.Fail("conflict", "PR 仓库或固定提交已变更，请重新读取；未创建审查授权")
		}
		out.CardID, out.CardVersion, out.ProjectID, out.ProjectPolicyVersion = id, card.Version, p.ID, p.PolicyVersion
		out.Material.RepositoryID, out.Material.HeadRepositoryID, out.Material.Number = s.RepositoryID, s.HeadRepositoryID, s.Number
		out.Material.Head, out.Material.Base, out.Material.TargetBranch = s.Head, s.Base, s.BaseBranch
		if p.Paused {
			add("project_paused")
		}
		if !cfg.Enabled {
			add("inspection_disabled")
		}
		if s.State != "open" {
			add("pr_not_open")
		}
		if s.Draft && !in.IncludeDraft {
			add("draft_requires_explicit_review")
		}
		if s.HeadRepositoryID != s.RepositoryID {
			add("fork_snapshot_unsupported")
		}
		if s.BaseBranch != p.TargetBranch {
			add("target_branch_mismatch")
		}
		if s.AuthorID <= 0 {
			add("author_identity_unknown")
		}

		// A card bound to a real task must use that task's existing immutable
		// candidate authority, not this separate ordinary-PR planning route.
		if card.Binding == nil || card.Binding.NodeID == "" {
			add("development_node_unassigned")
		} else {
			out.DevelopmentNodeID = card.Binding.NodeID
			if card.Binding.TaskID != "" {
				add("existing_task_requires_candidate_review")
			}
			if card.Binding.NodeID == in.ReviewNodeID {
				add("same_node_self_check_only")
			}
			var developer domain.Node
			if e = tx.Get("node", card.Binding.NodeID, &developer); e != nil && !errors.Is(e, domain.ErrNotFound) {
				return e
			}
			if developer.ID != card.Binding.NodeID || developer.Revoked {
				add("development_node_unavailable")
			}
		}
		now := w.Service.Now()
		round := card.LatestRound
		// A bounded age is for display only. Execution must still reread the
		// provider's exact identity and all authorization facts on admission.
		out.CurrentObservation = round != nil && round.Source == "center" && round.ObserverNodeID == "" &&
			round.Head == s.Head && round.Base == s.Base && !round.ObservedAt.IsZero() &&
			!now.Before(round.ObservedAt) && now.Sub(round.ObservedAt) <= 5*time.Minute && card.EvidenceFailure == ""
		if !out.CurrentObservation {
			add("current_center_observation_unavailable")
		}

		baseline, e := initialization(tx)
		if e != nil {
			return e
		}
		scopeReady := baselineGate(tx, nil, false) == nil && baseline.ApprovedBaseline != nil && len(baseline.ApprovedBaseline.AllowedRoots) > 0
		if !scopeReady {
			add("approved_scope_unavailable")
		} else {
			out.BaselineVersion, out.BaselineDigest = baseline.ApprovedVersion, baseline.ApprovedDigest
		}
		var goal domain.PlanningDocument
		if e = tx.Get("planning_document", "current", &goal); e == nil {
			out.GoalVersion, out.GoalAuthorizationVersion = goal.Version, goal.AuthorizationVersion
		} else if !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		if out.CurrentObservation && scopeReady {
			if len(round.ChangedFiles) == 0 || len(round.ChangedFiles) > 500 {
				add("bounded_changed_files_unavailable")
			} else {
				seen := map[string]bool{}
				for _, path := range round.ChangedFiles {
					// Do not expose protected or ambiguous paths in this prospective
					// material list, and never silently broaden a file to a directory.
					if seen[path] || gitops.ScopeSensitivePath(path) || strings.ContainsAny(path, "*?[") ||
						strings.HasSuffix(path, "/") || validateTaskScope(tx, []string{path}) != nil {
						out.Material.ExcludedFileCount++
						continue
					}
					seen[path] = true
					out.Material.AllowedFileCandidates = append(out.Material.AllowedFileCandidates, path)
				}
				sort.Strings(out.Material.AllowedFileCandidates)
				if out.Material.ExcludedFileCount != 0 {
					add("changed_files_outside_review_material_scope")
				}
			}
		}
		var n domain.Node
		if e = tx.Get("node", in.ReviewNodeID, &n); e != nil && !errors.Is(e, domain.ErrNotFound) {
			return e
		}
		if n.ID != in.ReviewNodeID || n.Revoked {
			add("reviewer_unavailable")
		} else {
			out.ReviewNodeVersion = n.Version
			settings, e := automation(tx)
			if e != nil {
				return e
			}
			_, _, optionsValid := taskExecution(n, in.Tool, settings)
			for _, c := range n.Capabilities {
				if c.Tool == in.Tool && c.Review && c.ReadOnly && available(n.Capabilities, in.Tool) &&
					nodeAllows(n, in.Tool, "review") && optionsValid && executionPreflightReady(n, in.Tool, "review") {
					out.ReviewRoleObserved = true
				}
			}
			if !out.ReviewRoleObserved {
				add("review_role_not_ready")
			}
			if n.LastSeen.IsZero() || now.Before(n.LastSeen) || now.Sub(n.LastSeen) > 30*time.Second {
				add("reviewer_offline")
			}
			runs, e := store.List[domain.Run](tx, "run")
			if e != nil {
				return e
			}
			slots := 0
			for _, r := range runs {
				if r.NodeID == n.ID && (active(r) || r.State == "lost" && !r.Quiescent) {
					slots++
				}
			}
			held, e := hasDSHReservation(tx, dshFollowupSlot, n.ID)
			if e != nil {
				return e
			}
			if held {
				slots++
			}
			if slots >= n.Capacity {
				add("reviewer_busy")
			}
		}

		// These facts do not currently exist for ordinary external PRs. A
		// different node ID is not independent identity; GitHub's filenames are
		// not a pinned byte manifest (renames, symlinks, submodules, redaction).
		// Keep both false even if every preceding advisory gate passes.
		add("independent_execution_identity_unverified")
		add("fixed_read_only_material_unverified")
		add("explicit_review_authorization_missing")
		return nil
	})
	return out, e
}

func externalReviewOID(s string) bool {
	o, e := gitops.ParseOID(s)
	return e == nil && o.String() == s
}
