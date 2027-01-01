package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"strings"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

var runtimeOutput = regexp.MustCompile(`(?i)Node\.js\s+(v[0-9]+\.[0-9]+\.[0-9]+)`)
var flagToken = regexp.MustCompile(`--[a-z][a-z-]*(?:=|\b)`)
var assertionOutput = regexp.MustCompile(`(?im)(?:AssertionError|ERR_ASSERTION|^# tests [1-9][0-9]*\s*$|^not ok [1-9][0-9]*\b|^ok [1-9][0-9]*\b)`)

func reviewDigest(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }

// Only observed native command completion events are used. No new execution,
// path access, tool permission or raw command/output transmission is added.
func observeReviewCommand(event agent.Event, workDir string) (domain.ReviewCommandObservation, bool) {
	var envelope struct {
		Item struct {
			Type     string `json:"type"`
			Command  string `json:"command"`
			Output   string `json:"aggregated_output"`
			ExitCode *int   `json:"exit_code"`
		} `json:"item"`
	}
	if event.Type != "item.completed" || json.Unmarshal(event.Data, &envelope) != nil || envelope.Item.Type != "command_execution" ||
		envelope.Item.ExitCode == nil || !reviewNodeInvocation(envelope.Item.Command) {
		return domain.ReviewCommandObservation{}, false
	}
	i := envelope.Item
	v := domain.ReviewCommandObservation{CommandSHA256: reviewDigest(i.Command), Subject: "review_sandbox", Runtime: "node", Parameters: []string{}, ExitCode: *i.ExitCode, Result: "command_failed", PathCategory: "unknown", AssertionEvidence: "unknown"}
	v.ExactTestArgs = exactReviewTestArgs(i.Command)
	seen := map[string]bool{}
	for _, match := range flagToken.FindAllString(i.Command, -1) {
		flag := strings.TrimSuffix(match, "=")
		if domain.ReviewObservationParameter(flag) && !seen[flag] {
			v.Parameters = append(v.Parameters, flag)
			seen[flag] = true
		}
	}
	if len(i.Output) == 0 {
		v.Result = "output_missing"
		return v, true
	}
	v.OutputSHA256 = reviewDigest(i.Output)
	if m := runtimeOutput.FindStringSubmatch(i.Output); len(m) > 1 {
		v.Runtime += " " + m[1]
	}
	lo := strings.ToLower(i.Output)
	if strings.Contains(lo, "assertionerror") || strings.Contains(lo, "err_assertion") {
		v.AssertionEvidence = "assertion_error_reported"
		if v.ExitCode != 0 {
			v.Result = "assertion_failed"
		}
	} else if assertionOutput.MatchString(i.Output) {
		v.AssertionEvidence = "test_cases_reported"
	}
	if v.ExitCode != 0 && v.AssertionEvidence == "unknown" && strings.Contains(lo, "eperm") && (strings.Contains(lo, "realpath") || strings.Contains(lo, "lstat")) && (strings.Contains(lo, "module") || strings.Contains(lo, "resolve")) {
		v.Result, v.PathCategory, v.AssertionEvidence = "preparation_failed", "module_resolution", "not_observed"
		if reviewParentResolution(i.Output, workDir) {
			v.PathCategory = "parent_resolution"
		}
	} else if v.ExitCode == 0 {
		v.Result = "command_passed"
	}
	return v, true
}

var deniedPath = regexp.MustCompile(`(?i)(?:lstat|realpath)\s+['"]([^'"]+)['"]`)

func reviewParentResolution(output, workDir string) bool {
	m := deniedPath.FindStringSubmatch(output)
	if len(m) < 2 || workDir == "" {
		return false
	}
	normalized := func(s string) string { return strings.ToLower(path.Clean(strings.ReplaceAll(s, "\\", "/"))) }
	p, w := normalized(m[1]), normalized(workDir)
	return p != "." && p != w && strings.HasPrefix(w, strings.TrimSuffix(p, "/")+"/")
}

// A recognized direct invocation can expose its exact safe argv; wrapper
// commands retain the digest and identified flags only.
func exactReviewTestArgs(command string) []string {
	fields := strings.Fields(command)
	if len(fields) < 2 || len(fields) > 17 || !strings.EqualFold(fields[0], "node") && !strings.EqualFold(fields[0], "node.exe") {
		return nil
	}
	for _, f := range fields[1:] {
		if !domain.ReviewSafeTestArg(f) {
			return nil
		}
	}
	return fields[1:]
}
func reviewNodeInvocation(command string) bool {
	trim := strings.TrimSpace(command)
	fields := strings.Fields(trim)
	if len(fields) == 0 || strings.ContainsAny(trim, ";|><") || strings.Contains(trim, "&&") {
		return false
	}
	name := strings.ToLower(strings.Trim(fields[0], "'\""))
	if name == "node" || name == "node.exe" || strings.HasSuffix(name, "/node") || strings.HasSuffix(name, "\\node.exe") {
		return true
	}
	lower := strings.ToLower(trim)
	if !(strings.Contains(name, "powershell") || strings.Contains(name, "pwsh") || strings.HasSuffix(name, "bash") || strings.HasSuffix(name, "sh")) {
		return false
	}
	for _, marker := range []string{" -command ", " -c ", " -lc "} {
		if i := strings.Index(lower, marker); i >= 0 {
			inner := strings.Trim(strings.TrimSpace(trim[i+len(marker):]), "'\"")
			parts := strings.Fields(inner)
			if len(parts) > 0 && (strings.EqualFold(parts[0], "node") || strings.EqualFold(parts[0], "node.exe")) {
				return true
			}
		}
	}
	return false
}
