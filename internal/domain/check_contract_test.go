package domain

import (
	"strings"
	"testing"
)

func TestCheckPathContractsAreBoundedAndDoNotGrantSourceAuthority(t *testing.T) {
	for _, name := range []string{"/absolute", "../escape", "out/../source", "C:/out", "out\\file", ".git/objects/**", "out//file", "out/["} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateCheckPaths(Check{OutputPaths: []string{name}}); err == nil {
				t.Fatal("unsafe output declaration accepted", name)
			}
		})
	}
	for _, check := range []Check{
		{RequiredPaths: []string{"src/**"}}, {RequiredPaths: []string{"manifest", "manifest"}},
		{OutputPaths: strings.Split(strings.Repeat("x,", 129), ",")},
	} {
		if err := ValidateCheckPaths(check); err == nil {
			t.Fatal("invalid input/output contract accepted", check)
		}
	}
	for _, check := range []Check{{}, {RequiredPaths: []string{"package-lock.json", "src/入口.ts"}, OutputPaths: []string{"build/**", "cache/**"}}} {
		if err := ValidateCheckPaths(check); err != nil {
			t.Fatal("valid/legacy check rejected", err)
		}
	}
}

func TestRuntimeRequirementCannotUseLegacyPassingReceipt(t *testing.T) {
	c := Check{Name: "unit", Command: "node", Runtime: "node", RequiredPaths: []string{"tests/a.js"}}
	r := CheckResult{Name: "unit", Passed: true, ExitCode: 0}
	if ChecksPassed([]Check{c}, []CheckResult{r}) {
		t.Fatal("old receipt silently satisfied new runtime requirement")
	}
	r.Diagnostic = &CheckDiagnostic{Runtime: "node", RuntimeVersion: "v22.0.0", Stage: "command_execution", WorkingDirectory: ".", RequiredPaths: c.RequiredPaths, AssertionState: "unknown"}
	if !ChecksPassed([]Check{c}, []CheckResult{r}) {
		t.Fatal("valid explicit runtime receipt rejected")
	}
}
