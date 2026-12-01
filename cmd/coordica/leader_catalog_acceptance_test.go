package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

func TestV01V18LeaderCatalogCLI(t *testing.T) {
	root := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const acp = "fixture-acp"
	definition := agent.Definition{ID: acp, Protocol: agent.ProtocolACP, Executables: []string{executable},
		Cancel: true, Review: true, ReviewMode: "ask", CloseMethod: "session/close",
		Resume: true, ResumeMethod: "session/resume",
		VersionArgs: leaderCatalogAcceptanceACPArgs("fixture-version"),
		StartArgs:   leaderCatalogAcceptanceACPArgs("fixture-catalog-selection")}
	toolsFile := filepath.Join(root, "tools.json")
	data, err := json.Marshal([]agent.Definition{definition})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolsFile, data, 0600); err != nil {
		t.Fatal(err)
	}

	fixture := leaderCatalogAcceptance{root: root, executable: executable}
	fixture.start(t, toolsFile)
	initial := fixture.configuration(t)
	codexChoice := domain.LeaderSelection{Tool: "codex", Model: leaderCatalogAcceptanceCodexModel, ReasoningEffort: "ultra"}
	acpChoice := domain.LeaderSelection{Tool: acp, Model: fixtureLeaderModel, ReasoningEffort: "high"}
	if len(initial.Capabilities) != 2 {
		t.Fatalf("expected only the two fixture catalogs, got %+v", initial.Capabilities)
	}
	assertLeaderCatalogOption(t, initial, codexChoice, agent.ProtocolCodex)
	assertLeaderCatalogOption(t, initial, acpChoice, agent.ProtocolACP)

	fixture.save(t, initial.Version, codexChoice, "select-codex", "")
	saved := fixture.configuration(t)
	if saved.Selection != codexChoice || saved.Version != initial.Version+1 {
		t.Fatalf("Codex fixture selection was not saved exactly: %+v", saved)
	}
	for _, tc := range []struct {
		name    string
		choice  domain.LeaderSelection
		problem string
	}{
		{"model-from-other-tool", domain.LeaderSelection{Tool: "codex", Model: acpChoice.Model, ReasoningEffort: acpChoice.ReasoningEffort},
			"HTTP 400: model is not reported by this tool"},
		{"effort-from-other-tool", domain.LeaderSelection{Tool: acp, Model: acpChoice.Model, ReasoningEffort: codexChoice.ReasoningEffort},
			"HTTP 400: reasoning effort is not supported by the selected model"},
		{"unknown-tool", domain.LeaderSelection{Tool: "missing-tool", Model: acpChoice.Model, ReasoningEffort: acpChoice.ReasoningEffort},
			"HTTP 409: selected Leader tool is not available on this center host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture.save(t, saved.Version, tc.choice, tc.name, tc.problem)
			got := fixture.configuration(t)
			if got.Selection != saved.Selection || got.Version != saved.Version {
				t.Fatalf("rejected choice changed saved selection or version: %+v", got)
			}
		})
	}

	fixture.save(t, saved.Version, acpChoice, "select-acp", "")
	fixture.stop()
	fixture.start(t, toolsFile)
	got := fixture.configuration(t)
	if got.Selection != acpChoice || got.Version != saved.Version+1 {
		t.Fatalf("ACP fixture selection did not survive restart exactly: %+v", got)
	}
	assertLeaderCatalogOption(t, got, codexChoice, agent.ProtocolCodex)
	assertLeaderCatalogOption(t, got, acpChoice, agent.ProtocolACP)
	var state domain.Snapshot
	fixture.read(t, "state", &state)
	if state.Automation.Enabled || state.Project != nil || len(state.Tasks)+len(state.Runs)+len(state.PlanningRuns) != 0 {
		t.Fatal("saving the Leader choice started project or execution work")
	}
}

func assertLeaderCatalogOption(t *testing.T, config domain.LeaderConfiguration, choice domain.LeaderSelection, protocol string) {
	t.Helper()
	for _, capability := range config.Capabilities {
		if capability.Tool != choice.Tool {
			continue
		}
		if capability.Available && capability.Protocol == protocol && capability.ModelDiscovery == "reported" {
			for _, model := range capability.Models {
				if model.ID == choice.Model && slices.Contains(model.ReasoningEfforts, choice.ReasoningEffort) {
					return
				}
			}
		}
		t.Fatalf("fixture catalog did not report %s with correct protocol and choices: %+v", choice.Tool, capability)
	}
	t.Fatalf("missing fixture catalog for %s", choice.Tool)
}

func (f leaderCatalogAcceptance) configuration(t *testing.T) domain.LeaderConfiguration {
	t.Helper()
	var config domain.LeaderConfiguration
	f.read(t, "leader/configuration", &config)
	return config
}

func (f leaderCatalogAcceptance) read(t *testing.T, path string, target any) {
	t.Helper()
	out, err := f.ctl(t, "", "--path", path)
	if err != nil {
		t.Fatalf("ctl GET %s: %v\n%s", path, err, out)
	}
	if err := json.Unmarshal(out, target); err != nil {
		t.Fatalf("ctl GET %s returned invalid JSON: %v\n%s", path, err, out)
	}
}

func (f leaderCatalogAcceptance) save(t *testing.T, version int64, choice domain.LeaderSelection, key, wantProblem string) {
	t.Helper()
	body, err := json.Marshal(domain.LeaderConfigureRequest{ExpectedVersion: version, Selection: choice})
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.ctl(t, string(body), "--method", "POST", "--path", "leader/configuration", "--body-file", "-", "--key", key)
	if wantProblem != "" {
		if err == nil || !strings.Contains(string(out), wantProblem) {
			t.Fatalf("ctl accepted choice or returned the wrong problem, wanted %s: %v\n%s", wantProblem, err, out)
		}
	} else if err != nil {
		t.Fatalf("ctl POST leader/configuration: %v\n%s", err, out)
	}
}

func (f leaderCatalogAcceptance) ctl(t *testing.T, body string, args ...string) ([]byte, error) {
	t.Helper()
	return f.command(t.Context(), "ctl", append([]string{"--center", f.origin,
		"--token-file", filepath.Join(f.root, "center", "owner.token")}, args...), body)
}
