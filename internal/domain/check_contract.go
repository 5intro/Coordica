package domain

import (
	"path"
	"strings"
)

// Check paths are Owner policy, not a task's write permission. Inputs are
// literal repository paths; outputs permit only disposable untracked files.
func ValidateCheckPaths(check Check) error {
	if check.Runtime != "" {
		executable := strings.ToLower(path.Base(strings.ReplaceAll(check.Command, "\\", "/")))
		executable = strings.TrimSuffix(executable, ".exe")
		switch check.Runtime {
		case "node":
			if executable != "node" {
				return Fail("invalid_input", "node runtime probe requires the configured node executable")
			}
			// The opt-in Node check contract uses explicit test files, not
			// platform-dependent wildcard expansion by a shell.
			nodeTest, skip := false, false
			for _, a := range check.Args {
				if a == "--test" {
					nodeTest = true
					continue
				}
				if skip {
					skip = false
					continue
				}
				if a == "--test-name-pattern" || a == "--test-skip-pattern" {
					skip = true
					continue
				}
				if nodeTest && !strings.HasPrefix(a, "-") && strings.ContainsAny(a, "*?[") {
					lower := strings.ToLower(a)
					if strings.HasSuffix(lower, ".js") || strings.HasSuffix(lower, ".mjs") || strings.HasSuffix(lower, ".cjs") || strings.HasSuffix(lower, ".ts") {
						return Fail("invalid_input", "Node test paths must use explicit filenames; list them in args and required_paths")
					}
				}
			}
		case "python":
			if executable != "python" && executable != "python3" && executable != "py" {
				return Fail("invalid_input", "python runtime probe requires the configured Python executable")
			}
		case "go":
			if executable != "go" {
				return Fail("invalid_input", "Go runtime probe requires the configured go executable")
			}
		default:
			return Fail("invalid_input", "unsupported runtime preflight")
		}
	}

	for _, list := range []struct {
		paths   []string
		literal bool
	}{{check.RequiredPaths, true}, {check.OutputPaths, false}} {
		if len(list.paths) > 128 {
			return Fail("invalid_input", "check inputs and outputs are limited to 128 paths each")
		}
		seen := map[string]bool{}
		for _, name := range list.paths {
			if !ChatText(name, 4096, true) || strings.ContainsAny(name, "\\\x00\r\n:") ||
				strings.HasPrefix(name, "/") || seen[name] {
				return Fail("invalid_input", "check paths must be unique repository-relative paths")
			}
			seen[name] = true
			for _, component := range strings.Split(name, "/") {
				if component == "" || component == "." || component == ".." || strings.EqualFold(component, ".git") {
					return Fail("invalid_input", "check paths cannot include dot, parent or Git metadata components")
				}
				if _, err := path.Match(component, ""); err != nil || list.literal && strings.ContainsAny(component, "*?[") {
					return Fail("invalid_input", "required check inputs must be literal paths; outputs may use valid globs")
				}
			}
		}
	}
	return nil
}

func CheckOutputs(checks []Check) []string {
	var outputs []string
	seen := map[string]bool{}
	for _, check := range checks {
		for _, output := range check.OutputPaths {
			if !seen[output] {
				outputs = append(outputs, output)
				seen[output] = true
			}
		}
	}
	return outputs
}
