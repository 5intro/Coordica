package nodedelivery

import (
	"context"
	"errors"
	"os"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
	"coordica/internal/process/checkexec"
)

// LocalTest uses the same supervised check runner and Git-output verifier as
// Center validation. Callers must supply a dedicated clean checkout at the
// exact candidate and recorded local self-review; no model is launched here.
func LocalTest(git *gitops.Client, workspace string, selfReview func(context.Context, Grant) (bool, error)) Test {
	return func(ctx context.Context, g Grant) (Evidence, error) {
		e := Evidence{Head: g.Spec.Head, Quiescent: true}
		if git == nil || selfReview == nil {
			return e, errors.New("local check dependencies missing")
		}
		for _, check := range g.Checks {
			if check.Name == "" || check.Command == "" || check.TimeoutSeconds < 1 || check.TimeoutSeconds > 3600 {
				return e, errors.New("invalid authorized check")
			}
			if err := domain.ValidateCheckPaths(check); err != nil {
				return e, err
			}
		}
		// Both sources of declared outputs are fixed by the Center grant.
		// Old grants only carry per-check outputs; they cannot manufacture
		// additional suite authority. Validate before executing any checks.
		outputs := append(domain.CheckOutputs(g.Checks), g.SuiteOutputPaths...)
		if _, err := gitops.NewScope(outputs, nil); err != nil {
			return e, err
		}
		sha := gitops.OID(g.Spec.Head)
		if err := git.VerifyClean(ctx, workspace, sha); err != nil {
			e.Quiescent = !errors.Is(err, process.ErrTreeNotStopped)
			return e, err
		}
		checks, quiet, err := checkexec.Run(ctx, workspace, g.Checks, checkEnvironment())
		e.Checks = checks
		e.Quiescent = quiet
		if err != nil || !quiet {
			return e, errors.New("local supervised checks failed or did not stop")
		}
		if err := git.VerifyCheckOutputs(ctx, workspace, sha, outputs); err != nil {
			e.Quiescent = !errors.Is(err, process.ErrTreeNotStopped)
			return e, err
		}
		reviewed, err := selfReview(ctx, g)
		if err != nil || !reviewed {
			e.Quiescent = !errors.Is(err, process.ErrTreeNotStopped)
			return e, errors.New("local self-review missing")
		}
		if err := git.VerifyCheckOutputs(ctx, workspace, sha, outputs); err != nil {
			e.Quiescent = !errors.Is(err, process.ErrTreeNotStopped)
			return e, err
		}
		e.SelfReview = "reviewed"
		return e, nil
	}
}

func checkEnvironment() []string {
	// Positive allowlist rather than inherit arbitrary local tokens. This is
	// environmental hygiene, not same-user filesystem credential isolation.
	names := map[string]bool{"PATH": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true, "HOME": true, "USERPROFILE": true, "TEMP": true, "TMP": true, "TMPDIR": true, "LANG": true, "LC_ALL": true, "GOCACHE": true, "GOPATH": true, "GOMODCACHE": true}
	var env []string
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if ok && names[strings.ToUpper(name)] {
			env = append(env, entry)
		}
	}
	return env
}
