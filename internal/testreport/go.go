// Package testreport interprets bounded structured process output. It grants
// no task authority and never turns command success into case-level evidence.
package testreport

import (
	"bufio"
	"encoding/json"
	"strings"
)

type goEvent struct {
	Action  string
	Package string
	Test    string
}

type goCaseCounts struct {
	started, passed int
	bad             string
}
type goPackageResults struct {
	finished, packageFailed bool
	cases                   map[string]*goCaseCounts
}

// goReport reads the whole report once. Malformed, oversized, or truncated
// streams cannot be represented as successful cases.
func goReport(output string) map[string]*goPackageResults {
	if len(output) >= 256<<10 {
		return nil
	}
	packages := map[string]*goPackageResults{}
	scan := bufio.NewScanner(strings.NewReader(output))
	scan.Buffer(make([]byte, 4096), 256<<10)
	for scan.Scan() {
		var event goEvent
		if json.Unmarshal(scan.Bytes(), &event) != nil || event.Action == "" || event.Package == "" {
			return nil
		}
		p := packages[event.Package]
		if p == nil {
			p = &goPackageResults{cases: map[string]*goCaseCounts{}}
			packages[event.Package] = p
		}
		if event.Test == "" {
			if event.Action == "start" {
				p.finished = false
			}
			p.finished = p.finished || event.Action == "pass" || event.Action == "fail" || event.Action == "skip"
			p.packageFailed = p.packageFailed || event.Action == "fail" || event.Action == "skip"
			continue
		}
		p.finished = false
		c := p.cases[event.Test]
		if c == nil {
			c = &goCaseCounts{}
			p.cases[event.Test] = c
		}
		switch event.Action {
		case "run":
			c.started++
		case "pass":
			c.passed++
		case "fail":
			c.bad = "failed"
		case "skip":
			if c.bad == "" {
				c.bad = "skipped"
			}
		}
	}
	if scan.Err() != nil {
		return nil
	}
	return packages
}
func (p *goPackageResults) state(test string) string {
	if p == nil || !p.finished {
		return "unreported"
	}
	c := p.cases[test]
	if c == nil {
		return "unrun"
	}
	if c.started != c.passed && c.bad == "" || c.started == 0 && c.passed > 0 {
		return "unreported"
	}
	if c.started == 0 {
		return "unrun"
	}
	if c.bad != "" {
		return c.bad
	}
	if p.packageFailed {
		return "incomplete_suite"
	}
	return "passed"
}

// GoCase requires a complete package terminal event and an actual test run.
func GoCase(output, externalID string) string {
	parts := strings.Split(externalID, "#")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "unreported"
	}
	return goReport(output)[parts[0]].state(parts[1])
}

// GoCases returns only observed cases, with the same parser used by GoCase.
// The map excludes unknown and unrun tests rather than inventing results.
func GoCases(output string) map[string]string {
	out := map[string]string{}
	for name, p := range goReport(output) {
		for test := range p.cases {
			state := p.state(test)
			if state != "unreported" && state != "unrun" {
				out[name+"#"+test] = state
			}
		}
	}
	return out
}
