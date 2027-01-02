package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// A narrow execution-parameter revision is not a new normative baseline.
// Persist the exact original/current check lists and baseline binding; ordinary
// policy edits keep their existing full invalidation path.
type checkParameterRevision struct {
	BaselineDigest    string
	PolicyVersion     int64
	TestPolicyVersion int64
	Original, Current []domain.Check
}

var pythonCommand = regexp.MustCompile(`^python(?:[0-9]+(?:\.[0-9]+)?)?(?:\.exe)?$`)
var pySelector = regexp.MustCompile(`^-(?:[23](?:\.[0-9]+)?(?:-(?:32|64))?|V:[A-Za-z0-9._/-]+)$`)

func sameCheck(a, b domain.Check) bool {
	return a.Name == b.Name && a.Command == b.Command && a.Runtime == b.Runtime && a.TimeoutSeconds == b.TimeoutSeconds &&
		sameStrings(a.Args, b.Args) && sameStrings(a.RequiredPaths, b.RequiredPaths) && sameStrings(a.OutputPaths, b.OutputPaths)
}
func sameChecks(a, b []domain.Check) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameCheck(a[i], b[i]) {
			return false
		}
	}
	return true
}

// Python -B prevents bytecode writes but does not remove or replace business
// tests. Arbitrary argument replacement, command substitution or path policy
// changes require the ordinary explicit policy/baseline review.
func pythonBytecodeCorrection(old, proposed domain.Check) bool {
	command := strings.ToLower(path.Base(strings.ReplaceAll(old.Command, "\\", "/")))
	pos := 0
	if command == "py" || command == "py.exe" {
		if len(old.Args) > 0 && pySelector.MatchString(old.Args[0]) {
			pos = 1
		} else if len(old.Args) > 0 && (strings.HasPrefix(old.Args[0], "-V:") || strings.HasPrefix(old.Args[0], "-2") || strings.HasPrefix(old.Args[0], "-3") ||
			slices.Contains([]string{"-0", "-0p", "--list", "--list-paths", "-V", "install", "uninstall", "list", "help"}, old.Args[0])) {
			// Unrecognized launcher selector: never insert ahead of it.
			return false
		}
	} else if !pythonCommand.MatchString(command) {
		return false
	}
	if len(old.Args) <= pos || slices.Contains(old.Args, "-B") {
		return false
	}
	expected := old
	expected.Args = slices.Insert(slices.Clone(old.Args), pos, "-B")
	return sameCheck(expected, proposed)
}

func revisedPythonChecks(old, proposed []domain.Check) bool {
	if len(old) == 0 || len(old) != len(proposed) {
		return false
	}
	changed := false
	for i := range old {
		if sameCheck(old[i], proposed[i]) {
			continue
		}
		if !pythonBytecodeCorrection(old[i], proposed[i]) {
			return false
		}
		changed = true
	}
	return changed
}

func checkParameterPolicyMatches(tx *store.Tx, v domain.Initialization, p domain.Project) bool {
	if v.PolicyDigest == initializationPolicy(p) {
		return true
	}
	var revision checkParameterRevision
	if tx.Get("check_parameter_revision", "current", &revision) != nil ||
		revision.BaselineDigest != v.Digest || revision.PolicyVersion != p.PolicyVersion ||
		revision.TestPolicyVersion > p.TestPolicyVersion || !sameChecks(revision.Current, p.Checks) ||
		!revisedPythonChecks(revision.Original, revision.Current) {
		return false
	}
	p.Checks = revision.Original
	return v.PolicyDigest == initializationPolicy(p)
}

// The narrow parameter revision can safely repeat checks for stopped,
// unreviewed fixed candidates. Never discard an existing review, approval,
// live execution, unconfirmed publication or not-yet-fixed preparation.
func checkParameterCandidateQuiet(tx *store.Tx, p domain.Project, c domain.Candidate, runs []domain.Run) error {
	blocked := func() error {
		return domain.Fail("busy", "其他候选已进入审查、批准或外部交付，须先安全处理；检查参数修订不可重置其授权")
	}
	if (c.State != "prechecking" && c.State != "reviewing") || c.Review != nil || c.ApprovedCommit != "" ||
		c.PullRequest != nil || c.NodeDelivery != nil || c.CheckPlan == nil || c.CheckPlan.Digest == "" ||
		c.CheckPlan.PolicyVersion != p.TestPolicyVersion {
		return blocked()
	}
	var task domain.Task
	if err := tx.Get("task", c.TaskID, &task); err != nil {
		return err
	}
	if task.State != "awaiting_integration" || task.CurrentRunID != "" || task.CurrentCandidateID != c.ID ||
		task.ReservedSeconds != 0 || task.ApprovedVersion == 0 || task.AuthorizationVersion != c.AuthorizationVersion ||
		task.BaselineVersion != c.BaselineVersion || task.BaselineDigest != c.BaselineDigest || c.PolicyVersion != p.PolicyVersion {
		return blocked()
	}
	if err := goalAuthority(tx, &task, false); err != nil {
		return err
	}
	for _, oid := range []string{c.Base, c.Head, c.Main, c.Commit} {
		if _, err := gitops.ParseOID(oid); err != nil {
			return blocked()
		}
	}
	unsigned := *c.CheckPlan
	unsigned.Digest = ""
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return err
	}
	if Hash(string(raw)) != c.CheckPlan.Digest {
		return blocked()
	}
	var binding pullRequestBinding
	if err := tx.Get("pull_request", c.TaskID, &binding); err == nil {
		return blocked() // even known PRs require separate reconciliation
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	verified := false
	for _, run := range runs {
		if run.TaskID != c.TaskID {
			continue
		}
		if !run.Quiescent || run.FinishedAt == nil || run.Kind == "review" && run.CandidateID == c.ID {
			return blocked()
		}
		if run.ID == c.CheckRunID {
			verified = run.Kind == "validation" && run.State == "succeeded" && run.Generation == task.Generation &&
				run.CandidateID == c.ID && run.Base == c.Commit && run.CheckPlanDigest == c.CheckPlan.Digest &&
				run.AuthorizationVersion == task.AuthorizationVersion && run.PolicyVersion == p.PolicyVersion &&
				run.BaselineVersion == task.BaselineVersion && run.BaselineDigest == task.BaselineDigest
		}
	}
	if c.State == "reviewing" && (!verified || !domain.ChecksPassed(c.CheckPlan.Checks, c.Checks)) {
		return blocked()
	}
	// All original check/output evidence is archived by the existing
	// revision loop. No original source or task authorization is changed.
	return nil
}

func (s *Service) ReviseCheckParameters(ctx context.Context, a Actor, key string, req domain.ProjectPolicyRequest) (json.RawMessage, error) {
	if e := owner(a); e != nil {
		return nil, e
	}
	return s.mutate(ctx, a, key, "project.check_parameters", req, func(tx *store.Tx) (any, error) {
		p, e := getProject(tx)
		if e != nil {
			return nil, e
		}
		if e = version(p.Version, req.ExpectedVersion); e != nil {
			return nil, e
		}
		if !p.Paused {
			return nil, domain.Fail("conflict", "pause project before changing check parameters")
		}
		if e = requireQuiescence(tx, ""); e != nil {
			return nil, e
		}
		if e = initializationQuietWithCandidateGate(tx, checkParameterCandidateQuiet); e != nil {
			return nil, e
		}
		if busy, err := initializationBusy(tx); err != nil {
			return nil, err
		} else if busy {
			return nil, domain.Fail("busy", "initialization must stop before changing check parameters")
		}
		if e = nodeDeliveryQuiet(tx); e != nil {
			return nil, e
		}
		if e = baselineGate(tx, nil, false); e != nil {
			return nil, e
		}
		if !sameStrings(p.ProtectedPaths, req.ProtectedPaths) || !revisedPythonChecks(p.Checks, req.Checks) {
			return nil, domain.Fail("invalid_input", "only adding Python -B without changing commands, tests, inputs, outputs or protection can preserve the baseline")
		}
		v, e := initialization(tx)
		if e != nil {
			return nil, e
		}
		previousChecks := p.Checks
		original := previousChecks
		if v.PolicyDigest != initializationPolicy(p) {
			var prior checkParameterRevision
			if e = tx.Get("check_parameter_revision", "current", &prior); e != nil {
				return nil, e
			}
			original = prior.Original
		}
		p.Checks = req.Checks
		p.TestPolicyVersion++
		p.Version++
		if e = domain.ValidateProject(p); e != nil {
			return nil, e
		}
		revision := checkParameterRevision{BaselineDigest: v.Digest, PolicyVersion: p.PolicyVersion, TestPolicyVersion: p.TestPolicyVersion, Original: original, Current: p.Checks}
		if !revisedPythonChecks(original, p.Checks) {
			return nil, domain.Fail("invalid_input", "parameter revision no longer matches confirmed baseline")
		}
		candidates, e := store.List[domain.Candidate](tx, "candidate")
		if e != nil {
			return nil, e
		}
		for _, c := range candidates {
			switch c.State {
			case "landed", "invalidated", "rejected", "accepted":
				continue // failed fixed candidates retain their old evidence and need explicit recheck
			case "landing", "reconciling":
				return nil, domain.Fail("busy", "publication must be reconciled before changing check parameters")
			case "prechecking", "reviewing":
				// Rebuild the exact same candidate's plan (only baseline command
				// parameters changed, suite selections remain fixed).
				if c.CheckPlan == nil || len(c.CheckPlan.Checks) < len(original) {
					return nil, domain.Fail("conflict", "candidate lacks a fixed check plan")
				}
				plan := *c.CheckPlan
				if !sameChecks(plan.Checks[:len(original)], previousChecks) || plan.PolicyVersion != p.TestPolicyVersion-1 {
					return nil, domain.Fail("conflict", "candidate check plan differs from approved project checks")
				}
				plan.Checks = append(slices.Clone(p.Checks), plan.Checks[len(original):]...)
				plan.PolicyVersion, plan.Digest = p.TestPolicyVersion, ""
				raw, err := json.Marshal(plan)
				if err != nil {
					return nil, err
				}
				plan.Digest = Hash(string(raw))
				if e = archiveCandidateChecks(tx, c); e != nil {
					return nil, e
				}
				resetCandidateChecks(&c, plan)
				if e = tx.Put("candidate", c.ID, c); e != nil {
					return nil, e
				}
			default:
				return nil, domain.Fail("conflict", "unsupported candidate state during check parameter revision")
			}
		}
		if e = tx.Put("project", p.ID, p); e != nil {
			return nil, e
		}
		if e = tx.Put("check_parameter_revision", "current", revision); e != nil {
			return nil, e
		}
		if e = tx.Put("check_parameter_revision_history", ID("check_revision_"), revision); e != nil {
			return nil, e
		}
		return p, s.audit(tx, a, "project.check_parameters", p.ID, "Python -B only; baseline retained; fresh check policy")
	})
}

// Reuse the fixed suite selection only when every intervening test-policy
// version is an independently recorded narrow check-parameter revision.
// Otherwise the caller must fall back to the conservative suite rebuild.
func fixedParameterCheckPlan(tx *store.Tx, c domain.Candidate, p domain.Project) (domain.CheckPlan, bool, error) {
	old := c.CheckPlan
	if old == nil || old.PolicyVersion >= p.TestPolicyVersion || len(old.Checks) < len(p.Checks) {
		return domain.CheckPlan{}, false, nil
	}
	current := slices.Clone(old.Checks[:len(p.Checks)])
	history, err := store.List[checkParameterRevision](tx, "check_parameter_revision_history")
	if err != nil {
		return domain.CheckPlan{}, false, err
	}
	byVersion := map[int64]checkParameterRevision{}
	for _, revision := range history {
		if revision.BaselineDigest != c.BaselineDigest || revision.PolicyVersion != p.PolicyVersion ||
			revision.TestPolicyVersion <= old.PolicyVersion || revision.TestPolicyVersion > p.TestPolicyVersion {
			continue
		}
		if previous, exists := byVersion[revision.TestPolicyVersion]; exists &&
			(!sameChecks(previous.Current, revision.Current) || !sameChecks(previous.Original, revision.Original)) {
			return domain.CheckPlan{}, false, nil
		}
		byVersion[revision.TestPolicyVersion] = revision
	}
	if int64(len(byVersion)) != p.TestPolicyVersion-old.PolicyVersion {
		return domain.CheckPlan{}, false, nil
	}
	for v := old.PolicyVersion + 1; v <= p.TestPolicyVersion; v++ {
		revision, ok := byVersion[v]
		if !ok || !revisedPythonChecks(revision.Original, revision.Current) || !revisedPythonChecks(current, revision.Current) {
			return domain.CheckPlan{}, false, nil
		}
		current = revision.Current
	}
	if !sameChecks(current, p.Checks) {
		return domain.CheckPlan{}, false, nil
	}
	// Validate the retained plan identity and its selected suites against
	// current project metadata; a restored DB on a different OS cannot run
	// a suite outside its platform contract merely because the checks match.
	unsigned := *old
	unsigned.Digest = ""
	encoded, err := json.Marshal(unsigned)
	if err != nil {
		return domain.CheckPlan{}, false, err
	}
	if Hash(string(encoded)) != old.Digest {
		return domain.CheckPlan{}, false, nil
	}
	valid, err := fixedSuiteSelectionStillApplicable(tx, c)
	if err != nil || !valid {
		return domain.CheckPlan{}, false, err
	}
	plan := *old
	plan.Checks = append(slices.Clone(p.Checks), old.Checks[len(p.Checks):]...)
	plan.PolicyVersion, plan.Digest = p.TestPolicyVersion, ""
	raw, err := json.Marshal(plan)
	if err != nil {
		return domain.CheckPlan{}, false, err
	}
	plan.Digest = Hash(string(raw))
	return plan, true, nil
}

func fixedSuiteSelectionStillApplicable(tx *store.Tx, c domain.Candidate) (bool, error) {
	p, err := getProject(tx)
	if err != nil {
		return false, err
	}
	suites, err := store.List[domain.TestSuite](tx, "test_suite")
	if err != nil {
		return false, err
	}
	sort.Slice(suites, func(i, j int) bool { return suites[i].ID < suites[j].ID })
	remaining := c.CheckPlan.Checks[len(p.Checks):]
	var outputs []string
	for _, suite := range suites {
		if !suite.Enabled || suite.Stage != "merge" {
			continue
		}
		checks := slices.Clone(suite.Checks)
		for i := range checks {
			checks[i].Name = suite.ID + "/" + checks[i].Name
		}
		selected := len(checks) > 0 && len(remaining) >= len(checks) && sameChecks(remaining[:len(checks)], checks)
		if !selected {
			if c.Protected || len(suite.MatchPaths) == 0 {
				return false, nil
			}
			continue
		}
		if !domain.TestPlatformAllowed(suite, runtime.GOOS) {
			return false, domain.Fail("test_platform", "original required merge suite unavailable on this center platform")
		}
		remaining = remaining[len(checks):]
		outputs = append(outputs, suite.OutputPaths...)
	}
	outputs = append(outputs, domain.CheckOutputs(c.CheckPlan.Checks)...)
	return len(remaining) == 0 && sameStrings(outputs, c.CheckPlan.OutputPaths), nil
}

func resetCandidateChecks(c *domain.Candidate, plan domain.CheckPlan) {
	c.CheckPlan = &plan
	c.State = "prechecking"
	c.Checks = nil
	c.CheckRunID = ""
	c.Review = nil
	c.ApprovedCommit = ""
	c.Detail = "Owner approved revised check parameters; fresh validation and review required"
	c.Version++
}

// Keep prior review/check evidence at the exact candidate version before
// regenerating its check plan, including reviewed candidates rejected on
// final validation. Run evidence is separately immutable.
func archiveCandidateChecks(tx *store.Tx, c domain.Candidate) error {
	return tx.Put("candidate_check_history", fmt.Sprintf("%s:%d", c.ID, c.Version), c)
}

// A text-only Owner agreement revision carries the previously approved
// operational correction to the new baseline identity. It never changes
// the original policy or the effective check list.
func carryCheckParameterRevision(tx *store.Tx, oldDigest, newDigest string) error {
	p, err := getProject(tx)
	if err != nil {
		return err
	}
	var revision checkParameterRevision
	if err = tx.Get("check_parameter_revision", "current", &revision); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	if revision.BaselineDigest != oldDigest || revision.PolicyVersion != p.PolicyVersion ||
		!sameChecks(revision.Current, p.Checks) {
		return nil
	}
	revision.BaselineDigest = newDigest
	if err = tx.Put("check_parameter_revision", "current", revision); err != nil {
		return err
	}
	return tx.Put("check_parameter_revision_history", ID("check_revision_"), revision)
}
