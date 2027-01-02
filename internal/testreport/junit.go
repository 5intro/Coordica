package testreport

import (
	"encoding/xml"
	"io"
	"strconv"
	"strings"
)

type JUnitCase struct {
	Name, Class, File, State string
	Line                     int
}

// JUnitCases accepts only a complete standalone JUnit document, not arbitrary
// log fragments. It does not follow external entities, references or file paths.
func JUnitCases(output string) []JUnitCase {
	if len(output) == 0 || len(output) >= 256<<10 {
		return nil
	}
	d := xml.NewDecoder(strings.NewReader(output))
	depth := 0
	root := ""
	done := false
	var out []JUnitCase
	var item *JUnitCase
	caseDepth := 0
	terminal := false
	var stack []string
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil
		}
		switch v := t.(type) {
		case xml.Directive:
			return nil
		case xml.StartElement:
			if done {
				return nil
			}
			depth++
			n := v.Name.Local
			stack = append(stack, n)
			if depth == 1 {
				root = n
				if n != "testsuites" && n != "testsuite" {
					return nil
				}
			}
			if n == "testcase" {
				if item != nil || depth <= 1 || stack[len(stack)-2] != "testsuite" || len(out) >= 2500 {
					return nil
				}
				item = &JUnitCase{State: "passed"}
				caseDepth = depth
				terminal = false
				for _, a := range v.Attr {
					switch a.Name.Local {
					case "name":
						item.Name = a.Value
					case "classname":
						item.Class = a.Value
					case "file":
						item.File = a.Value
					case "line":
						item.Line, _ = strconv.Atoi(a.Value)
					case "status":
						if a.Value != "run" && a.Value != "passed" && a.Value != "" {
							item.State = "unreported"
						}

					}
				}
				if item.Name == "" || len(item.Name) > 1024 || len(item.Class) > 1024 || len(item.File) > 1024 {
					return nil
				}
			} else if item != nil && depth == caseDepth+1 && (n == "failure" || n == "error" || n == "skipped") {
				if terminal {
					return nil
				}
				terminal = true
				item.State = map[string]string{"failure": "failed", "error": "environment_error", "skipped": "skipped"}[n]
			}
		case xml.EndElement:
			if item != nil && depth == caseDepth && v.Name.Local == "testcase" {
				out = append(out, *item)
				item = nil
			}
			depth--
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			if depth == 0 {
				done = true
			}
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(v)) != "" {
				return nil
			}
		}
	}
	if root == "" || !done || depth != 0 || item != nil {
		return nil
	}
	return out
}

// JUnitCaseState requires an exact report identifier and source path. Duplicate
// names (for example retries without a distinct identifier) cannot be green.
func JUnitCaseState(output, file, externalID string) string {
	count := 0
	state := "unreported"
	for _, item := range JUnitCases(output) {
		if item.File == file && item.Class+"#"+item.Name == externalID {
			count++
			state = item.State
		}
	}
	if count != 1 {
		return "unreported"
	}
	return state
}
