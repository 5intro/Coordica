package domain

import (
	"regexp"
	"strings"
)

// ReviewCommandObservation is bounded Runner-observed tool telemetry, not a
// registered check, independent test authorization or acceptance result.
type ReviewCommandObservation struct {
	CommandSHA256     string   `json:"command_sha256"`
	OutputSHA256      string   `json:"output_sha256,omitempty"`
	Subject           string   `json:"subject"`
	Runtime           string   `json:"runtime"`
	ExactTestArgs     []string `json:"exact_test_args,omitempty"`
	Parameters        []string `json:"parameters"`
	ExitCode          int      `json:"exit_code"`
	Result            string   `json:"result"`
	PathCategory      string   `json:"path_category"`
	AssertionEvidence string   `json:"assertion_evidence"`
}

var reviewDigestRE = regexp.MustCompile(`^[a-f0-9]{64}$`)
var reviewRuntimeRE = regexp.MustCompile(`^node(?: v[0-9]+\.[0-9]+\.[0-9]+)?$`)

func ReviewObservationParameter(v string) bool {
	switch v {
	case "--test", "--preserve-symlinks", "--preserve-symlinks-main", "--test-only", "--test-reporter", "--test-name-pattern":
		return true
	}
	return false
}

// Full argv is shown only for narrowly recognized relative Node test files
// and literal compatibility/test flags. No secret-bearing arbitrary arguments.
var safeReviewTestPath = regexp.MustCompile(`^(?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_.-]+\.(?:test\.(?:js|mjs|cjs|ts)|(?:js|mjs|cjs|ts))$`)

func ReviewSafeTestArg(v string) bool {
	if ReviewObservationParameter(v) {
		return v != "--test-name-pattern" && v != "--test-reporter"
	}
	return len(v) <= 256 && !strings.Contains(v, "..") && safeReviewTestPath.MatchString(v)
}
func ValidateReviewCommandObservations(rows []ReviewCommandObservation) error {
	if len(rows) > 16 {
		return Fail("invalid_input", "审查命令观察超过上限")
	}
	for _, v := range rows {
		if !reviewDigestRE.MatchString(v.CommandSHA256) || v.OutputSHA256 != "" && !reviewDigestRE.MatchString(v.OutputSHA256) ||
			v.Subject != "review_sandbox" || !reviewRuntimeRE.MatchString(v.Runtime) || len(v.Parameters) > 8 || len(v.ExactTestArgs) > 16 || v.ExitCode < -1 || v.ExitCode > 65535 {
			return Fail("invalid_input", "审查命令观察不合法")
		}
		for _, p := range v.Parameters {
			if !ReviewObservationParameter(p) {
				return Fail("invalid_input", "审查参数超出允许的诊断字段")
			}
		}
		for _, arg := range v.ExactTestArgs {
			if !ReviewSafeTestArg(arg) {
				return Fail("invalid_input", "不安全的审查测试参数")
			}
		}
		switch v.Result {
		case "preparation_failed", "assertion_failed", "command_passed", "command_failed", "output_missing":
		default:
			return Fail("invalid_input", "未知审查检查结果")
		}
		switch v.PathCategory {
		case "parent_resolution", "module_resolution", "unknown":
		default:
			return Fail("invalid_input", "未知路径类别")
		}
		switch v.AssertionEvidence {
		case "assertion_error_reported", "test_cases_reported", "not_observed", "unknown":
		default:
			return Fail("invalid_input", "未知断言证据")
		}
		if v.Result == "assertion_failed" && (v.ExitCode == 0 || v.AssertionEvidence != "assertion_error_reported" || v.OutputSHA256 == "") || v.Result == "output_missing" && (v.OutputSHA256 != "" || v.AssertionEvidence != "unknown") || v.Result == "command_passed" && (v.ExitCode != 0 || v.OutputSHA256 == "") || v.Result == "preparation_failed" && (v.ExitCode == 0 || (v.PathCategory != "parent_resolution" && v.PathCategory != "module_resolution") || v.AssertionEvidence != "not_observed") {
			return Fail("invalid_input", "审查命令分类与退出或断言证据不一致")
		}
	}
	return nil
}
