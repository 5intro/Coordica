// Package nodedelivery provides the restart-safe, node-local part of a
// delegated GitHub delivery. It owns no Center authorization or credentials.
package nodedelivery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/filelock"
	"coordica/internal/gitops"
	"coordica/internal/localfile"
)

// Grant is a fixed candidate contract issued after Center authority checks.
// The NodeID is the paired identifier, not the display name. Merge permission
// is separate from permission to create a working branch.
type Grant struct {
	DeliveryID                                      string
	AllowedPaths, ProtectedPaths                    []string
	ProjectID, TaskID, NodeID, RunID, CandidateID   string
	Generation, AuthorizationVersion, PolicyVersion int64
	Spec                                            domain.PullRequestSpec
	PreviousHead                                    string
	Checks                                          []domain.Check
	// Only the fixed plan's additional suite output paths are stored here.
	// Per-check outputs already travel in Checks. Omit an empty extension so
	// a legacy grant with exactly the same output authority remains valid.
	SuiteOutputPaths []string `json:",omitempty"`
	CenterFinalMerge bool     `json:",omitempty"`
}

type Evidence struct {
	Quiescent bool
	Head      string
	Checks    []domain.CheckResult
	// SelfReview is a local record, not a GitHub review or a status check.
	SelfReview string
}

type Receipt struct {
	Acknowledged bool
	WaitReason   string
	Grant        Grant
	Evidence     *Evidence
	PullRequest  *domain.PullRequestStatus
	Stage        string
}

// Authority checks the current Center generation, active node binding and
// candidate/permission; action is "test", "branch", "pr", "inspect", or "merge".
// Calls must fail closed while disconnected. The merge action additionally
// requires Center's independent review and explicit publication authority.
type Authority func(context.Context, Grant, string) error
type Test func(context.Context, Grant) (Evidence, error)

type BranchHost interface {
	UpdateWorkBranch(context.Context, string, string, string, gitops.OID, gitops.OID) error
}
type PullHost interface {
	Ensure(context.Context, domain.PullRequestSpec) (domain.PullRequestStatus, error)
	Inspect(context.Context, domain.PullRequestSpec) (domain.PullRequestStatus, error)
	Merge(context.Context, domain.PullRequestSpec) (string, error)
}

type Worker struct {
	DataDir, WorkDir, NodeID string
	Authorize                Authority
	Test                     Test
	Branches                 BranchHost
	Pulls                    PullHost
}

var taskID = regexp.MustCompile(`^task_[A-Za-z0-9_-]{1,128}$`)
var oid = regexp.MustCompile(`^[a-f0-9]{40}$`)

func (w Worker) validate(g Grant) error {
	if w.NodeID == "" || w.NodeID != g.NodeID || g.ProjectID == "" || g.DeliveryID == "" || g.RunID == "" || g.CandidateID == "" ||
		!taskID.MatchString(g.TaskID) || g.Generation < 1 || g.AuthorizationVersion < 1 || g.PolicyVersion < 1 ||
		!filepath.IsAbs(w.DataDir) || !filepath.IsAbs(w.WorkDir) ||
		w.Authorize == nil || w.Test == nil || w.Branches == nil || w.Pulls == nil {
		return errors.New("node delivery grant or local dependencies invalid")
	}
	spec := g.Spec
	rep, err := domain.GitHubRepository("https://github.com/" + spec.Repository)
	if err != nil || rep != spec.Repository || spec.Branch != "coordica/"+g.TaskID ||
		!oid.MatchString(spec.Head) || !oid.MatchString(spec.Base) || spec.Number < 0 ||
		(g.PreviousHead != "" && !oid.MatchString(g.PreviousHead)) || len(g.Checks) == 0 ||
		!domain.ValidLiteralBranch(spec.TargetBranch) || strings.HasPrefix(spec.TargetBranch, "coordica/") {
		return errors.New("node delivery grant repository, branch or checks invalid")
	}
	return domain.ValidatePublication(domain.Project{RepositoryURL: "https://github.com/" + rep, Publication: &domain.PublicationPolicy{Mode: "github", RequiredChecks: spec.RequiredChecks, ReviewProviders: spec.ReviewProviders}})
}

// Workspace isolates checks and their declared outputs by the authorized
// delivery ID. An Owner-approved failed-test retry receives a new ID and a
// fresh fixed snapshot; a repeated grant retains its own checkout and receipt.
func Workspace(dataDir string, g Grant) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%q/%q", g.ProjectID, g.CandidateID, g.Spec.Head, g.DeliveryID)))
	return filepath.Join(dataDir, "delivery-workspaces", hex.EncodeToString(sum[:16]), "工作区")
}

func receiptPath(dir string, g Grant) string {
	// Stable across replay, with separate generation/candidate records; the
	// Center must not grant another generation until uncertain writes reconcile.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%q/%d/%q/%q", g.ProjectID, g.TaskID, g.NodeID, g.Generation, g.CandidateID, g.DeliveryID)))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
}

func save(path string, r Receipt) error {
	r.Acknowledged = false
	return writeReceipt(path, r)
}
func writeReceipt(path string, r Receipt) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return localfile.WritePrivate(path, b)
}

// cloneGrant preserves the exact contract while detaching every nested mutable
// slice/map. Independent Advance callers may legitimately share an input grant.
func cloneGrant(g Grant) Grant {
	g.AllowedPaths = slices.Clone(g.AllowedPaths)
	g.ProtectedPaths = slices.Clone(g.ProtectedPaths)
	g.Spec.RequiredChecks = slices.Clone(g.Spec.RequiredChecks)
	g.Spec.ReviewProviders = slices.Clone(g.Spec.ReviewProviders)
	for i := range g.Spec.ReviewProviders {
		p := &g.Spec.ReviewProviders[i]
		p.Kinds = slices.Clone(p.Kinds)
		p.CheckNames = maps.Clone(p.CheckNames)
	}
	g.SuiteOutputPaths = slices.Clone(g.SuiteOutputPaths)
	g.Checks = slices.Clone(g.Checks)
	for i := range g.Checks {
		c := &g.Checks[i]
		c.Args = slices.Clone(c.Args)
		c.RequiredPaths = slices.Clone(c.RequiredPaths)
		c.OutputPaths = slices.Clone(c.OutputPaths)
	}
	return g
}

func load(path string, g Grant) (Receipt, error) {
	var r Receipt
	if info, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return Receipt{Grant: cloneGrant(g), Stage: "new"}, nil
	} else if err != nil {
		return r, err
	} else if info.Size() > 8<<20 {
		return r, errors.New("persisted node delivery receipt exceeds limit")
	}
	if err := localfile.CheckPrivate(path); err != nil {
		return r, err
	}
	f, err := os.Open(path)
	if err != nil {
		return r, err
	}
	defer f.Close()
	// Decode into a zero value. Decoding into Receipt{Grant:g} reuses slices
	// and maps belonging to the caller, can race another validation and can
	// overwrite the supplied stale grant before the identity comparison.
	decoder := json.NewDecoder(io.LimitReader(f, 8<<20))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&r); err != nil {
		return r, err
	}
	var trailing any
	if err = decoder.Decode(&trailing); err != io.EOF {
		return r, errors.New("invalid trailing node delivery receipt data")
	}
	if !reflect.DeepEqual(r.Grant, g) {
		return r, errors.New("persisted node delivery grant changed")
	}
	return r, nil
}

func validEvidence(g Grant, e Evidence) bool {
	if !e.Quiescent || e.Head != g.Spec.Head || e.SelfReview != "reviewed" || len(e.Checks) != len(g.Checks) {
		return false
	}
	for i, check := range e.Checks {
		if check.Name != g.Checks[i].Name || !check.Passed || check.ExitCode != 0 {
			return false
		}
	}
	return true
}

// Advance performs at most one mutating remote operation per call. Persisted
// intent precedes I/O. On reconnect the same branch lease and PR identity are
// reconciled with existing adapters, never by creating a fresh task or PR.
func (w Worker) Advance(ctx context.Context, g Grant) (Receipt, error) {
	g = cloneGrant(g)
	if err := w.validate(g); err != nil {
		return Receipt{}, err
	}
	dir := filepath.Join(w.DataDir, "node-delivery")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Receipt{}, err
	}
	path := receiptPath(dir, g)
	// Exclude different generations of the same task on this local host.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%q/%q", g.ProjectID, g.TaskID)))
	unlock, err := filelock.AcquireContext(ctx, filepath.Join(dir, hex.EncodeToString(sum[:])+".lock"))
	if err != nil {
		return Receipt{}, err
	}
	defer unlock()
	r, err := load(path, g)
	if err != nil {
		return r, err
	}
	spec := g.Spec
	if r.PullRequest != nil {
		spec.Number = r.PullRequest.Number
	}
	// Stored test evidence cannot be substituted by a later candidate.
	if r.Stage != "new" && r.Stage != "test_pending" && r.Stage != "test_failed" && (r.Evidence == nil || !validEvidence(g, *r.Evidence)) {
		return r, errors.New("missing fixed passing local evidence")
	}
	switch r.Stage {
	case "new":
		if err = w.Authorize(ctx, g, "test"); err != nil {
			return r, err
		}
		r.Stage = "test_pending"
		if err = save(path, r); err != nil {
			return r, err
		}
		evidence, testErr := w.Test(ctx, g)
		// Diagnostics must not export arbitrary process output/credentials.
		for i := range evidence.Checks {
			evidence.Checks[i].Output = ""
		}
		if evidence.SelfReview != "reviewed" {
			evidence.SelfReview = ""
		}
		r.Evidence = &evidence
		if testErr != nil || !validEvidence(g, evidence) {
			r.Stage = "test_failed"
			if err = save(path, r); err != nil {
				return r, err
			}
			return r, errors.New("local checks or self-review incomplete; requires fresh authorization")
		}
		r.Stage = "branch_pending"
		return r, save(path, r)
	case "test_pending":
		r.Evidence = &Evidence{Head: g.Spec.Head, Quiescent: false}
		r.Stage = "test_failed"
		if err = save(path, r); err != nil {
			return r, err
		}
		return r, errors.New("prior local test interruption lacks stop proof")
	case "test_failed":
		return r, errors.New("prior local test interrupted or failed; do not automatically rerun")
	case "branch_pending":
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if err = w.Authorize(ctx, g, "branch"); err != nil {
			return r, err
		}
		if err = w.Branches.UpdateWorkBranch(ctx, w.WorkDir, "https://github.com/"+spec.Repository, "refs/heads/"+spec.Branch, gitops.OID(g.PreviousHead), gitops.OID(spec.Head)); err != nil {
			return r, err
		}
		r.Stage = "pr_pending"
		return r, save(path, r)
	case "pr_pending":
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if err = w.Authorize(ctx, g, "pr"); err != nil {
			return r, err
		}
		facts, err := w.Pulls.Ensure(ctx, spec)
		if err != nil {
			return r, err
		}
		if !match(spec, facts) || facts.State != "open" {
			return r, errors.New("fixed PR not open at authorized head/base")
		}
		r.PullRequest = publicFacts(facts)
		r.Stage = "review_wait"
		return r, save(path, r)
	case "review_wait", "merge_pending":
		if g.CenterFinalMerge {
			if r.Stage != "review_wait" {
				return r, errors.New("member has no merge authority in Center-final mode")
			}
			// Member PR handoff is terminal for remote writes. Center owns
			// all actual merge observations and operations.
			return r, nil
		}
		return w.advanceMerge(ctx, path, r, spec)
	case "merged":
		return r, nil
	default:
		return r, errors.New("invalid persisted node delivery phase")
	}
}

func match(s domain.PullRequestSpec, f domain.PullRequestStatus) bool {
	return f.Number > 0 && (s.Number == 0 || s.Number == f.Number) && f.Branch == s.Branch && f.Head == s.Head && (f.Base == s.Base || f.State == "merged")
}

func (w Worker) advanceMerge(ctx context.Context, path string, r Receipt, spec domain.PullRequestSpec) (Receipt, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if spec.Number == 0 {
		return r, errors.New("missing fixed PR identity")
	}
	if err := w.Authorize(ctx, r.Grant, "inspect"); err != nil {
		return r, err
	}
	facts, err := w.Pulls.Inspect(ctx, spec)
	if err != nil {
		return r, err
	}
	if !match(spec, facts) {
		return r, errors.New("PR identity, head or base changed")
	}
	// A lost merge response is reconciled only with a positive exact-head
	// observation, never by treating a local self-review as a host approval.
	if facts.State == "merged" {
		if !oid.MatchString(facts.MergeCommit) || !domain.ExternalReviewsReady(spec.ReviewProviders, facts.ExternalReviews, spec.Head) {
			return r, domain.ErrPublicationNotReady
		}
		r.PullRequest = publicFacts(facts)
		r.Stage = "merged"
		return r, save(path, r)
	}
	// A stale open read cannot tell a rejected request from a merge still
	// in flight. Once sent, this intent is observation-only across restarts.
	if r.Stage == "merge_pending" {
		return r, errors.New("awaiting confirmation of the original merge")
	}
	r.PullRequest = publicFacts(facts)
	if facts.State != "open" || !facts.MergeReady || facts.CI != "success" || facts.Review == "changes_requested" ||
		!domain.ExternalReviewsReady(spec.ReviewProviders, facts.ExternalReviews, spec.Head) {
		if err = save(path, r); err != nil {
			return r, err
		}
		return r, domain.ErrPublicationNotReady
	}
	// The production host's Merge re-inspects branch protection and exact SHA,
	// uses GitHub's normal merge endpoint, and never overrides its policies.
	if err = w.Authorize(ctx, r.Grant, "merge"); err != nil {
		return r, err
	}
	r.Stage = "merge_pending"
	if err = save(path, r); err != nil {
		return r, err
	}
	if _, err = w.Pulls.Merge(ctx, spec); err != nil {
		// Only a definite refusal permits another attempt. The GitHub adapter
		// maps 405/409/422 to ErrPublicationNotReady and keeps 401/403 private.
		if errors.Is(err, domain.ErrPublicationNotReady) || err.Error() == "GitHub HTTP 401" || err.Error() == "GitHub HTTP 403" {
			r.Stage = "review_wait"
			if saveErr := save(path, r); saveErr != nil {
				return r, errors.Join(err, saveErr)
			}
		}
		return r, err
	}
	// Do not claim successful integration until next exact remote read.
	return r, nil
}

// publicFacts deliberately excludes third party free-form diagnostics and review
// comments. The Center must perform its own authenticated observation.
func publicFacts(f domain.PullRequestStatus) *domain.PullRequestStatus {
	return &domain.PullRequestStatus{Number: f.Number, URL: f.URL, Branch: f.Branch, Head: f.Head,
		Base: f.Base, State: f.State, CI: f.CI, Review: f.Review, MergeCommit: f.MergeCommit, MergeReady: f.MergeReady}
}

// UncertainLocalTest detects an interrupted local check before the Runner
// admits another execution or a supervised software restart. No inference
// from PID absence, wall clock, or a restarted process is accepted.
func UncertainLocalTest(dataDir string) (bool, error) {
	entries, err := os.ReadDir(filepath.Join(dataDir, "node-delivery"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dataDir, "node-delivery", entry.Name())
		if err = localfile.CheckPrivate(path); err != nil {
			return false, err
		}
		f, err := os.Open(path)
		if err != nil {
			return false, err
		}
		var r Receipt
		err = json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(&r)
		f.Close()
		if err != nil {
			return false, err
		}
		if r.Stage == "test_pending" || r.Stage == "test_failed" && (r.Evidence == nil || !r.Evidence.Quiescent) {
			return true, nil
		}
	}
	return false, nil
}
