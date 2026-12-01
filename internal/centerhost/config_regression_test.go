package centerhost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/domain"
)

func TestHostConfigEquivalentLeaderMapsCanRetry(t *testing.T) {
	for _, diskMap := range []string{"omitted", "empty", "populated"} {
		t.Run(diskMap, func(t *testing.T) {
			c, path, _, _ := hostFixture(t)
			if diskMap == "populated" {
				c.LeaderExecutables = map[string]string{"codex": c.CodexExecutable}
				path = filepath.Join(filepath.Dir(path), "overrides.json")
				if err := Save(path, c); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if diskMap == "empty" {
				before = bytes.Replace(before, []byte("{\n"), []byte("{\n  \"leader_executables\": {},\n"), 1)
				if err := os.WriteFile(path, before, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Load(path); err != nil {
				t.Fatal("saved fixture must be readable", err)
			}
			for _, empty := range []bool{false, true} {
				if diskMap != "populated" {
					c.LeaderExecutables = nil
					if empty {
						c.LeaderExecutables = map[string]string{}
					}
				}
				if err := Save(path, c); err != nil {
					t.Errorf("equivalent retry (explicit empty=%t) failed: %v", empty, err)
				}
				assertHostConfigBytes(t, path, before)
			}
		})
	}
}

func TestHostConfigRealChangesStillConflict(t *testing.T) {
	for _, change := range []string{"add_override", "change_override", "remove_override", "name", "branch", "check_args"} {
		t.Run(change, func(t *testing.T) {
			c, path, _, _ := hostFixture(t)
			if change != "add_override" {
				c.LeaderExecutables = map[string]string{"codex": c.CodexExecutable}
				path = filepath.Join(filepath.Dir(path), "overrides.json")
				if err := Save(path, c); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "add_override":
				c.LeaderExecutables = map[string]string{"codex": c.CodexExecutable}
			case "change_override":
				c.LeaderExecutables["codex"] = filepath.Join(filepath.Dir(c.Executable), "other-codex")
			case "remove_override":
				c.LeaderExecutables = map[string]string{}
			case "name":
				c.Name = "Other project"
			case "branch":
				c.Branch = "feature/other"
			case "check_args":
				c.Checks[0].Args = []string{"test", "-race", "./..."}
			}
			if err := Validate(c, path); err != nil {
				t.Fatal("changed fixture must remain valid", err)
			}
			if err := Save(path, c); err == nil || !strings.Contains(err.Error(), "conflicts") {
				t.Fatal("real configuration change must conflict", err)
			}
			assertHostConfigBytes(t, path, before)
		})
	}
}

func TestHostConfigEncodedSizeBoundary(t *testing.T) {
	for _, size := range []int{(64 << 10) - 1, 64 << 10, (64 << 10) + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			c, original, _, _ := hostFixture(t)
			path := filepath.Join(filepath.Dir(original), "new", "center.json")
			c.RuntimePath = ""
			raw, err := json.MarshalIndent(c, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			c.RuntimePath = strings.Repeat("x", size-len(raw))
			raw, err = json.MarshalIndent(c, "", "  ")
			if err != nil || len(raw) != size {
				t.Fatal("incorrect encoded boundary fixture", len(raw), err)
			}
			if err := Validate(c, path); err != nil {
				t.Fatal(err)
			}
			err = Save(path, c)
			if size > 64<<10 {
				if err == nil {
					_, loadErr := Load(path)
					t.Errorf("oversized Save succeeded; subsequent Load: %v", loadErr)
				}
				assertNoHostConfigFiles(t, path)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertHostConfigBytes(t, path, append(raw, '\n'))
			loaded, err := Load(path)
			if err != nil || loaded.RuntimePath != c.RuntimePath {
				t.Fatal("allowed boundary could not round trip", err)
			}
			if err := Save(path, c); err != nil {
				t.Fatal("boundary retry failed", err)
			}
		})
	}
}

func TestHostConfigRejectsEscapedJSONExpansionBeforeWriting(t *testing.T) {
	c, original, _, _ := hostFixture(t)
	before, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	c.RuntimePath = strings.Repeat("<", 12<<10)
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil || len(raw) <= 64<<10 || len(c.RuntimePath)+len(before) >= 64<<10 {
		t.Fatal("fixture must exceed limit only after JSON escaping", len(raw), err)
	}
	path := filepath.Join(filepath.Dir(original), "new", "center.json")
	if err := Validate(c, path); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, c); err == nil {
		t.Error("escaped JSON expansion exceeded the read limit")
	}
	assertNoHostConfigFiles(t, path)
	if err := Save(original, c); err == nil {
		t.Error("oversized replacement succeeded")
	}
	assertHostConfigBytes(t, original, before)
}

func TestHostConfigCompactBoundaryCanRetry(t *testing.T) {
	c, path, _, _ := hostFixture(t)
	c.RuntimePath = ""
	c.LeaderExecutables = map[string]string{"codex": c.CodexExecutable}
	compact, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	c.RuntimePath = strings.Repeat("x", maxConfigBytes-len(compact))
	compact, err = json.Marshal(c)
	if err != nil || len(compact) != maxConfigBytes {
		t.Fatal("incorrect compact boundary fixture", len(compact), err)
	}
	pretty, err := json.MarshalIndent(c, "", "  ")
	if err != nil || len(pretty) <= maxConfigBytes {
		t.Fatal("pretty output must exceed the save limit", len(pretty), err)
	}
	if err := os.WriteFile(path, compact, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatal("compact fixture must be readable", err)
	}
	if err := Save(path, c); err != nil {
		t.Fatal("equivalent compact retry failed", err)
	}
	assertHostConfigBytes(t, path, compact)
}

func TestHostConfigBranchValidationDoesNotDependOnChecks(t *testing.T) {
	for _, mode := range []string{"nil", "empty", "configured"} {
		t.Run(mode, func(t *testing.T) {
			c, original, _, _ := hostFixture(t)
			switch mode {
			case "nil":
				c.Checks = nil
			case "empty":
				c.Checks = []domain.Check{}
			}
			branches := []string{
				"", "-main", "bad..branch", "bad branch", "bad\tbranch", "bad\nbranch", "bad\rbranch", "bad\x00branch",
				"feature@{old", "release.lock", "release.lock/fix", "feature//bad", "/feature", "feature/", "main.",
				".hidden/fix", "feature/.hidden", "bad\x1fbranch", "bad\x7fbranch",
			}
			for _, char := range "~^:?*[\\" {
				branches = append(branches, "feature"+string(char)+"bad")
			}
			for i, branch := range branches {
				c.Branch = branch
				path := filepath.Join(filepath.Dir(original), fmt.Sprintf("invalid-%d", i), "center.json")
				if err := Validate(c, path); err == nil {
					t.Errorf("Validate accepted invalid branch %q", branch)
				}
				if err := Save(path, c); err == nil {
					t.Errorf("Save accepted invalid branch %q", branch)
				}
				assertNoHostConfigFiles(t, path)
			}
			for i, branch := range []string{"main", "feature/config-fix", "release/v1.2"} {
				c.Branch = branch
				path := filepath.Join(filepath.Dir(original), fmt.Sprintf("valid-%d.json", i))
				if err := Save(path, c); err != nil {
					t.Fatalf("valid branch %q rejected: %v", branch, err)
				}
				loaded, err := Load(path)
				if err != nil || loaded.Branch != branch || len(loaded.Checks) != len(c.Checks) {
					t.Fatal("valid branch/draft did not round trip", err)
				}
				if err := Save(path, c); err != nil {
					t.Fatal("valid branch/draft retry failed", err)
				}
			}
		})
	}
}

func assertHostConfigBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("saved configuration bytes changed", err)
	}
}

func assertNoHostConfigFiles(t *testing.T, path string) {
	t.Helper()
	for _, target := range []string{path, path + ".lock", filepath.Dir(path)} {
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Errorf("rejected config left filesystem state at %s: %v", target, err)
		}
	}
}
