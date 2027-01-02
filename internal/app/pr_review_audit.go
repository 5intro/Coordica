package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/prreview"
	"coordica/internal/store"
)

const (
	prReviewIssueKind   = "pr_review_issue"
	prReviewEventKind   = "pr_review_issue_event"
	prReviewRequestKind = "pr_review_human_request"
)

func prReviewTarget(card domain.PRInspectionCard) prreview.Target {
	return prreview.Target{RepositoryID: card.Summary.RepositoryID, Number: card.Summary.Number, Head: card.Summary.Head, Base: card.Summary.Base}
}

// Only complete authenticated root ancestry is usable. Replies with a missing
// parent or cycle are retained in round history but not minted as new issues.
func observedPRThreads(round domain.PRInspectionRound) (map[int64][]domain.PRInspectionComment, int) {
	rows := map[int64]domain.PRInspectionComment{}
	bad := map[int64]bool{}
	for _, c := range round.Comments {
		if c.Kind != "inline" || c.ID <= 0 {
			continue
		}
		if old, ok := rows[c.ID]; ok && old != c {
			bad[c.ID] = true
		}
		rows[c.ID] = c
	}
	out := map[int64][]domain.PRInspectionComment{}
	unlinked := 0
	for id, c := range rows {
		cur := id
		visited := map[int64]bool{}
		for {
			parent, ok := rows[cur]
			if !ok || bad[cur] || visited[cur] || parent.ThreadID <= 0 {
				unlinked++
				break
			}
			if parent.ThreadID == cur {
				out[cur] = append(out[cur], c)
				break
			}
			visited[cur] = true
			cur = parent.ThreadID
		}
	}
	for id := range out {
		sort.Slice(out[id], func(i, j int) bool { return out[id][i].ID < out[id][j].ID })
	}
	return out, unlinked
}

// Called only in the scanner's existing Center observation transaction.
// The ledger never changes task state, repair quota, external comments or PRs.
func recordPRReviewIssues(tx *store.Tx, p domain.Project, card domain.PRInspectionCard, round domain.PRInspectionRound) error {
	if round.Source != "center" || round.ObserverNodeID != "" || round.ObservedAt.IsZero() || !prReviewTarget(card).Valid() || round.Head != card.Summary.Head || round.Base != card.Summary.Base {
		return nil
	}
	repo, e := domain.GitHubRepository(p.RepositoryURL)
	if e != nil {
		return e
	}
	threads, _ := observedPRThreads(round)
	roots := []int64{}
	for root := range threads {
		roots = append(roots, root)
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	for _, root := range roots {
		comments := threads[root]
		var c domain.PRInspectionComment
		for _, r := range comments {
			if r.ID == root {
				c = r
				break
			}
		}
		if c.ID == 0 {
			continue
		}
		id := "prissue_" + Hash(fmt.Sprintf("%s/%d", card.ID, root))
		var issue domain.PRReviewIssue
		e = tx.Get(prReviewIssueKind, id, &issue)
		created := errors.Is(e, domain.ErrNotFound)
		if e != nil && !created {
			return e
		}
		if !created && (issue.CardID != card.ID || issue.ThreadID != root) {
			return domain.Fail("conflict", "PR issue stable identity mismatch")
		}
		if !created && issue.LastObservedAt.After(round.ObservedAt) {
			continue
		}
		raw, _ := json.Marshal(struct {
			Head, Base string
			Comments   []domain.PRInspectionComment
		}{round.Head, round.Base, comments})
		digest := Hash(string(raw))
		if created {
			issue = domain.PRReviewIssue{ID: id, CardID: card.ID, ThreadID: root, Episode: 1, FirstHead: round.Head, FirstBase: round.Base, FirstObservedAt: round.ObservedAt}
		}
		if issue.MetadataDigest != digest {
			issue.Version++
			issue.MetadataDigest = digest
			issue.AuthorID = c.AuthorID
			if gitops.ValidatePath(c.Path) == nil {
				issue.Path = reviewText(c.Path, 512)
			} else {
				issue.Path = ""
			}
			issue.Line = max(c.Line, 0)
			if issue.Line == 0 {
				issue.Line = max(c.OriginalLine, 0)
			}
			issue.SourceURL = fmt.Sprintf("https://github.com/%s/pull/%d#discussion_r%d", repo, card.Summary.Number, root)
			issue.CommentCount = len(comments)
			kind := "metadata_changed"
			if created {
				kind = "first_observed"
			}
			event := domain.PRReviewIssueEvent{CardID: card.ID, IssueID: issue.ID, IssueVersion: issue.Version, Head: round.Head, Base: round.Base, At: round.ObservedAt, Kind: kind, CommentCount: len(comments), MetadataDigest: digest}
			if e = tx.Put(prReviewEventKind, ID("prissueevent_"), event); e != nil {
				return e
			}
		}
		issue.LastHead, issue.LastBase, issue.LastObservedAt = round.Head, round.Base, round.ObservedAt
		if e = tx.Put(prReviewIssueKind, id, issue); e != nil {
			return e
		}
	}
	// Missing threads do not resolve or reopen. Projection marks awaiting recheck.
	return nil
}
func prReviewMaxAge(cfg domain.PRInspectionConfig) time.Duration {
	return time.Duration(max(60, min(cfg.IntervalSeconds, 3600))) * 2 * time.Second
}
func prReviewObservationCurrent(p domain.Project, cfg domain.PRInspectionConfig, card domain.PRInspectionCard, now time.Time) bool {
	repo, e := domain.GitHubRepository(p.RepositoryURL)
	if e != nil || !strings.EqualFold(repo, cfg.Repository) || !cfg.Enabled || p.Paused || cfg.ProjectID != p.ID || cfg.RepositoryID <= 0 || card.ProjectID != p.ID || card.Summary.RepositoryID != cfg.RepositoryID || !prReviewTarget(card).Valid() || card.EvidenceFailure != "" || card.LatestRound == nil || cfg.FailureCode != "" && cfg.FailureCode != "evidence_read_incomplete" {
		return false
	}
	r := card.LatestRound
	return r.Source == "center" && r.ObserverNodeID == "" && r.Head == card.Summary.Head && r.Base == card.Summary.Base && !r.ObservedAt.IsZero() && !now.Before(r.ObservedAt) && now.Sub(r.ObservedAt) <= prReviewMaxAge(cfg)
}

// Existing enrolled App/check/structured report adapter binds its report to a
// head only. Verify the current fenced receipt and current observed App check;
// never treat this as proof that the provider reviewed the present base.
func prProviderHeadEvidence(tx *store.Tx, p domain.Project, cfg domain.PRInspectionConfig, t domain.Task, c domain.Candidate, card domain.PRInspectionCard, now time.Time) ([]domain.PRReviewProviderReport, error) {
	out := []domain.PRReviewProviderReport{}
	if p.Publication == nil || len(p.Publication.ReviewProviders) == 0 || domain.ValidateExternalReviewGates(p.Publication.RequiredChecks, p.Publication.ReviewProviders) != nil {
		return out, nil
	}
	for _, provider := range p.Publication.ReviewProviders {
		for _, kind := range provider.Kinds {
			v := domain.PRReviewProviderReport{Provider: provider.Provider, Kind: kind, State: "evidence_missing"}
			f := c.PullRequest
			if f == nil || f.Number != card.Summary.Number || f.Head != card.Summary.Head || f.Base != card.Summary.Base || f.Branch != card.Summary.HeadBranch || f.URL != fmt.Sprintf("https://github.com/%s/pull/%d", cfg.Repository, card.Summary.Number) || f.State != "open" || f.SyncError != "" || f.SyncedAt.IsZero() || now.Before(f.SyncedAt) || now.Sub(f.SyncedAt) > prReviewMaxAge(cfg) {
				out = append(out, v)
				continue
			}
			var r domain.ExternalReview
			count := 0
			for _, x := range f.ExternalReviews {
				if x.Provider == provider.Provider && x.Kind == kind {
					r = x
					count++
				}
			}
			if count != 1 || (!domain.ExternalReviewVerdict(provider, r, c.Commit, "success") && !domain.ExternalReviewVerdict(provider, r, c.Commit, "failure")) || now.Before(r.ReportUpdatedAt) || r.URL != fmt.Sprintf("https://github.com/%s/pull/%d#issuecomment-%d", cfg.Repository, card.Summary.Number, r.ReportID) {
				out = append(out, v)
				continue
			}
			id := Hash(fmt.Sprintf("%s/%s/%s/%s/%d/%d/%s", t.ID, c.Commit, provider.Provider, kind, provider.ActorID, provider.AppID, provider.CheckNames[kind]))
			var receipt externalReviewReceipt
			e := tx.Get("external_review_receipt", id, &receipt)
			if e != nil && !errors.Is(e, domain.ErrNotFound) {
				return nil, e
			}
			if e != nil || receipt.Invalidated || receipt.ReportInvalidated || receipt.CheckID != r.CheckID || receipt.State != r.CheckState || receipt.ReportID != r.ReportID || !receipt.ReportUpdatedAt.Equal(r.ReportUpdatedAt) || receipt.ReportState != r.ReportState {
				out = append(out, v)
				continue
			}
			if card.LatestRound != nil {
				for _, check := range card.LatestRound.Checks {
					if check.ID == r.CheckID && check.AppID == r.AppID && check.Name == r.CheckName && check.State == r.CheckState {
						v.State, v.ReportID, v.CheckID, v.URL, v.HeadProofVerified = r.State, r.ReportID, r.CheckID, r.URL, true
						break
					}
				}
			}
			out = append(out, v)
		}
	}
	return out, nil
}
func prReviewRequestID(card domain.PRInspectionCard) string {
	return "prhuman_" + Hash(card.ID+"/"+card.Summary.Head+"/"+card.Summary.Base)
}
func readPRReviewCard(tx *store.Tx, id string) (domain.Project, domain.PRInspectionConfig, domain.PRInspectionCard, error) {
	var card domain.PRInspectionCard
	p, e := getProject(tx)
	if e != nil {
		return p, domain.PRInspectionConfig{}, card, e
	}
	cfg, e := readPRInspectionConfig(tx, p)
	if e != nil {
		return p, cfg, card, e
	}
	if e = tx.Get(prInspectionCardKind, id, &card); e != nil {
		return p, cfg, card, e
	}
	if card.ProjectID != p.ID || card.Summary.RepositoryID != cfg.RepositoryID {
		return p, cfg, card, domain.ErrNotFound
	}
	return p, cfg, card, nil
}
func buildPRReviewAudit(tx *store.Tx, p domain.Project, cfg domain.PRInspectionConfig, card domain.PRInspectionCard, now time.Time, issueBefore, eventBefore int64) (domain.PRReviewAudit, error) {
	out := domain.PRReviewAudit{CardID: card.ID, CardVersion: card.Version, Head: card.Summary.Head, Base: card.Summary.Base,
		ProviderReports: []domain.PRReviewProviderReport{}, PolicyReasons: []string{}, Issues: []domain.PRReviewIssueView{}, Events: []domain.PRReviewIssueEvent{}, LocalReceiptState: "no_fixed_pr_input", FormalApprovalProof: "reviewer_permission_and_base_unverified"}
	out.CurrentObservation = prReviewObservationCurrent(p, cfg, card, now)
	if card.LatestRound != nil {
		observed := card.LatestRound.ObservedAt
		out.ObservedAt = &observed
		for _, r := range card.LatestRound.Reviews {
			if r.State == "APPROVED" && r.Commit == card.Summary.Head {
				out.ApprovalEventsObserved++
			}
		}
		_, out.UnlinkedInlineComments = observedPRThreads(*card.LatestRound)
	}
	out.HumanRequestAvailable = out.CurrentObservation && card.Summary.State == "open" && !card.Summary.Draft
	var req domain.PRReviewHumanRequest
	e := tx.Get(prReviewRequestKind, prReviewRequestID(card), &req)
	if e == nil && req.CardID == card.ID && req.Head == card.Summary.Head && req.Base == card.Summary.Base {
		out.HumanRequest = &req
		out.HumanRequestAvailable = false
	} else if e != nil && !errors.Is(e, domain.ErrNotFound) {
		return out, e
	}
	out.NextStep = "request_internal_human_review"
	switch {
	case p.Paused:
		out.NextStep = "project_paused"
	case card.Summary.State != "open":
		out.NextStep = "pr_not_open"
	case card.Summary.Draft:
		out.NextStep = "draft_tracking_only"
	case !out.CurrentObservation:
		out.NextStep = "refresh_observation"
	case card.Binding == nil:
		out.NextStep = "confirm_attribution"
	}
	s := prreview.Snapshot{Target: prReviewTarget(card), Repository: cfg.Repository, State: card.Summary.State, Draft: card.Summary.Draft, Complete: out.CurrentObservation, AuthorAccountID: card.Summary.AuthorID, PolicyVersion: p.PolicyVersion}
	if out.ObservedAt != nil {
		s.ObservedAt = *out.ObservedAt
	}
	policy := prreview.Policy{RequireIndependentReview: true, MaxObservationAge: prReviewMaxAge(cfg)}
	if p.Publication != nil && len(p.Publication.ReviewProviders) > 0 && domain.ValidateExternalReviewPolicy(p.Publication.ReviewProviders) == nil {
		policy.AllowCloud = true
		policy.CloudProviders = p.Publication.ReviewProviders
	}
	if card.Binding != nil {
		out.BoundTaskID, out.BoundNodeID = card.Binding.TaskID, card.Binding.NodeID
		s.DevelopmentNode = card.Binding.NodeID
		var task domain.Task
		if card.Binding.TaskID != "" {
			e = tx.Get("task", card.Binding.TaskID, &task)
			if e != nil && !errors.Is(e, domain.ErrNotFound) {
				return out, e
			}
		}
		if task.ID != "" {
			dev, err := developmentNode(tx, task)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return out, err
			}
			if dev == "" || dev != card.Binding.NodeID {
				out.LocalReceiptState = "task_binding_changed"
				if out.HumanRequestAvailable {
					out.NextStep = "recheck_task_binding"
				}
			} else {
				s.Authorization = task.AuthorizationVersion
				policy.ReviewNode = task.ReviewNodeID
				var fixed domain.Candidate
				if task.CurrentCandidateID != "" {
					e = tx.Get("candidate", task.CurrentCandidateID, &fixed)
					if e != nil && !errors.Is(e, domain.ErrNotFound) {
						return out, e
					}
				}
				if fixed.ID != "" && fixed.Commit == card.Summary.Head && fixed.Main == card.Summary.Base && candidateAuthority(tx, task, p, fixed) && out.CurrentObservation {
					out.FixedCandidateID = fixed.ID
					out.LocalReceiptState = "current_candidate_review_required"
					out.ProviderReports, e = prProviderHeadEvidence(tx, p, cfg, task, fixed, card, now)
					if e != nil {
						return out, e
					}
					if fixed.Review != nil {
						var r domain.Run
						var receipt domain.Review
						var candidateID string
						if tx.Get("run", fixed.Review.RunID, &r) == nil && tx.Get("review_receipt", fixed.Review.RunID, &receipt) == nil && tx.Get("review_source_candidate", r.ID, &candidateID) == nil && r.ID != "" && r.Kind == "review" && finishedReviewEvidence(r) && r.CandidateID == fixed.ID && candidateID == fixed.ID && r.Base == fixed.Commit && receiptMatchesTask(r, task, p) && receipt.Candidate == fixed.Commit && receipt.RunID == r.ID && reflect.DeepEqual(receipt, *fixed.Review) && r.FinishedAt != nil && !now.Before(*r.FinishedAt) {
							out.LocalReceiptState = "current_receipt_identity_unverified"
							out.LocalReviewNodeID = r.NodeID
							if r.NodeID == dev {
								out.LocalReceiptState = "same_node_self_check"
							}
						} else {
							out.LocalReceiptState = "review_receipt_unverified"
						}
					}
					if out.HumanRequestAvailable {
						for _, report := range out.ProviderReports {
							if report.HeadProofVerified {
								out.NextStep = "verify_provider_review_base"
								break
							}
						}
						if out.LocalReceiptState == "current_receipt_identity_unverified" || out.LocalReceiptState == "same_node_self_check" {
							out.NextStep = "verify_independent_reviewer"
						}
					}
				} else if out.HumanRequestAvailable {
					out.NextStep = "await_fixed_pr_input"
				}
			}
		} else if out.HumanRequestAvailable {
			out.NextStep = "await_task_binding"
		}
	}
	// Neither role/permission+base proof for raw GitHub records nor actual
	// independent node account/principal nor provider base proof exists in the
	// current schema. Do not grant positive evidence by manufacturing flags.
	decision := prreview.Evaluate(s, policy, nil, nil, nil, now)
	out.ReviewPolicyMet, out.PolicyReasons, out.FormalApprovalsVerified, out.IndependentNode, out.TrustedCloud = decision.PolicyMet, decision.Reasons, decision.FormalApprovals, decision.IndependentNode, decision.TrustedCloud
	if out.HumanRequest != nil && out.NextStep == "request_internal_human_review" {
		out.NextStep = "internal_human_request_recorded"
	}
	issues, next, e := store.PRReviewAuditPage[domain.PRReviewIssue](tx, prReviewIssueKind, card.ID, issueBefore, 30)
	if e != nil {
		return out, e
	}
	out.IssueNext = next
	for _, issue := range issues {
		state := "needs_recheck"
		if out.CurrentObservation && issue.LastHead == card.Summary.Head && issue.LastBase == card.Summary.Base && issue.LastObservedAt.Equal(card.LatestRound.ObservedAt) {
			state = "metadata_observed_current_round"
		}
		key, _ := prreview.ReservationKey(prReviewTarget(card), issue.ID, issue.Episode)
		out.Issues = append(out.Issues, domain.PRReviewIssueView{PRReviewIssue: issue, State: state, RepairState: "code_defect_not_verified_no_reservation", ReservationPreview: key})
	}
	out.Events, out.EventNext, e = store.PRReviewAuditPage[domain.PRReviewIssueEvent](tx, prReviewEventKind, card.ID, eventBefore, 30)
	return out, e
}
func (w *PRInspection) ReviewAudit(ctx context.Context, a Actor, id string, issueBefore, eventBefore int64) (domain.PRReviewAudit, error) {
	var out domain.PRReviewAudit
	if e := owner(a); e != nil {
		return out, e
	}
	e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, cfg, card, e := readPRReviewCard(tx, id)
		if e != nil {
			return e
		}
		out, e = buildPRReviewAudit(tx, p, cfg, card, w.Service.Now(), issueBefore, eventBefore)
		return e
	})
	return out, e
}
func (w *PRInspection) RequestHumanReview(ctx context.Context, a Actor, key, id string, in domain.PRReviewHumanRequestInput) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	if !reasonValid(in.Reason) {
		return nil, domain.Fail("invalid_input", "请说明人工审查原因")
	}
	return w.Service.mutate(ctx, a, key, "pr_inspection.human_review."+id, in, func(tx *store.Tx) (any, error) {
		p, cfg, card, e := readPRReviewCard(tx, id)
		if e != nil {
			return nil, e
		}
		if e = version(card.Version, in.ExpectedVersion); e != nil {
			return nil, e
		}
		if !prReviewObservationCurrent(p, cfg, card, w.Service.Now()) || card.Summary.Draft || card.Summary.State != "open" || in.Head != card.Summary.Head || in.Base != card.Summary.Base {
			return nil, domain.Fail("conflict", "当前 PR 与审查提交或基线不一致；请先刷新巡检")
		}
		requestID := prReviewRequestID(card)
		var prior domain.PRReviewHumanRequest
		e = tx.Get(prReviewRequestKind, requestID, &prior)
		if e == nil {
			return prior, nil
		}
		if !errors.Is(e, domain.ErrNotFound) {
			return nil, e
		}
		req := domain.PRReviewHumanRequest{ID: requestID, CardID: card.ID, CardVersion: card.Version, Head: in.Head, Base: in.Base, At: w.Service.Now(), Actor: a.ID, Reason: reviewText(in.Reason, 1000), State: "recorded_not_sent"}
		if e = tx.Put(prReviewRequestKind, req.ID, req); e != nil {
			return nil, e
		}
		if e = w.Service.audit(tx, a, "pr_inspection.human_review_requested", card.ID, "internal request recorded only; no external notification or task authorization"); e != nil {
			return nil, e
		}
		return req, nil
	})
}
