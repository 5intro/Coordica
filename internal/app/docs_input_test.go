package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"coordica/internal/domain"
	"coordica/internal/jsoninput"
	"coordica/internal/store"
)

const docsFixtureMode = "COORDICA_TEST_DOCS_FORMATTER"
const v1Acceptance = "V1_ACCEPTANCE：导出必须保留原始换行和 <中文> & 数字。"
const v2Acceptance = "V2_OPPOSITE：导出必须删掉换行并转换为纯 ASCII。"
const unselectedAcceptance = "UNSELECTED_MATERIAL：未选需求的独立文字。"

type docsFormatterProposal struct {
	Kind           string                    `json:"kind"`
	InputSHA256    string                    `json:"input_sha256"`
	SourceSHA256   string                    `json:"source_sha256"`
	Use            string                    `json:"use"`
	ProposalOnly   bool                      `json:"proposal_only"`
	ProposedSource domain.RequirementContext `json:"proposed_source"`
}

// This fixture runs as a child test binary. Its only Center input is stdin.
func TestDocsInputFormatterFixture(t *testing.T) {
	if os.Getenv(docsFixtureMode) != "1" {
		t.Skip("subprocess fixture")
	}
	payload, err := io.ReadAll(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	var input docsRequirementEnvelope
	if err = jsoninput.Decode(payload, &input, 512<<10); err != nil {
		t.Fatal(err)
	}
	sourceDigest := sha256.Sum256(input.Requirement)
	if input.Version != 1 || !input.ProposalOnly || input.Manifest.Records != 1 ||
		input.Manifest.Bytes != len(input.Requirement) || input.Manifest.SHA256 != hex.EncodeToString(sourceDigest[:]) {
		t.Fatal("organizer received incomplete or mismatched input")
	}
	var source domain.RequirementContext
	if err = jsoninput.Decode(input.Requirement, &source, 512<<10); err != nil {
		t.Fatal(err)
	}
	inputDigest := sha256.Sum256(payload)
	err = json.NewEncoder(os.Stdout).Encode(docsFormatterProposal{
		Kind: "proposed_document", InputSHA256: hex.EncodeToString(inputDigest[:]), SourceSHA256: input.Manifest.SHA256,
		Use: input.Use, ProposalOnly: input.ProposalOnly, ProposedSource: source,
	})
	if err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func runDocsFormatterFixture(t *testing.T, input []byte) docsFormatterProposal {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), bin, "-test.run=^TestDocsInputFormatterFixture$")
	child.Dir = t.TempDir()
	child.Env = []string{docsFixtureMode + "=1"}
	child.Stdin = bytes.NewReader(input)
	output, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("offline formatter: %v (%s)", err, output)
	}
	return decodeTest[docsFormatterProposal](t, output, nil)
}

func selectDocsInputFixture(t *testing.T, s *Service, owner Actor, body string) (domain.Requirement, domain.InitializationRequirementSource) {
	t.Helper()
	ctx := t.Context()
	raw, err := s.CreateRequirement(ctx, owner, "docs-input-v1", domain.Requirement{Title: "Pinned documentation requirement", Body: body})
	requirement := decodeTest[domain.Requirement](t, raw, err)
	context, err := (Coordination{s}).Context(ctx, owner, domain.WorkContextQuery{
		Anchor: domain.WorkAnchor{Kind: "requirement", ID: requirement.ID}, Limit: 1,
	})
	if err != nil || !context.Current.Truncated || strings.Contains(context.Current.Text, v1Acceptance) {
		t.Fatalf("expected initial WorkContext to be only a preview: %v", err)
	}
	var selected *domain.InitializationRequirementSource
	if err = s.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		selected, err = selectInitializationRequirement(tx, owner, &context.Current.Reference)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return requirement, *selected
}

func readDocsInputFixture(t *testing.T, s *Service, projectID string, selected domain.InitializationRequirementSource) ([]byte, error) {
	t.Helper()
	var payload []byte
	err := s.DB.View(t.Context(), func(tx *store.Tx) error {
		var err error
		payload, err = serializeDocsRequirement(tx, projectID, selected)
		return err
	})
	return payload, err
}

func TestDocsInputDeliversOnlyExactHistoricalBytes(t *testing.T) {
	ctx := t.Context()
	s, owner, _ := initFixture(t)
	prefix := strings.Repeat("资料段落换行保留。\n", 60)
	body := prefix + v1Acceptance
	requirement, selected := selectDocsInputFixture(t, s, owner, body)
	currentPayload, err := readDocsInputFixture(t, s, "project", selected)
	current := decodeTest[docsRequirementEnvelope](t, currentPayload, err)
	if current.Use != "current_reference" || !current.ProposalOnly {
		t.Fatal("even a current reference can only supply a proposal")
	}
	if _, err = s.EditRequirement(ctx, owner, "docs-input-edit", requirement.ID, "revise", domain.RequirementEdit{
		ExpectedVersion: requirement.Version, Title: requirement.Title, Body: v2Acceptance, Reason: "Fixture opposite rule",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateRequirement(ctx, owner, "docs-input-unselected", domain.Requirement{Title: "Unselected", Body: unselectedAcceptance}); err != nil {
		t.Fatal(err)
	}
	before, err := s.Snapshot(ctx, owner)
	if err != nil || len(before.Requirements) != 2 {
		t.Fatalf("expected current and unselected fixture records: %v", err)
	}
	input, err := readDocsInputFixture(t, s, "project", selected)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(input, []byte("V2_OPPOSITE")) || bytes.Contains(input, []byte("UNSELECTED_MATERIAL")) ||
		bytes.Contains(input, []byte(selected.ScopeDigest)) || bytes.Contains(input, []byte(s.Dir)) {
		t.Fatal("organizer input included nonselected material or internal scope")
	}
	proposal := runDocsFormatterFixture(t, input)
	expected := domain.RequirementContext{
		ID: requirement.ID, ContentRevision: 1, State: "active", Title: requirement.Title, Body: body,
	}
	if proposal.Kind != "proposed_document" || !proposal.ProposalOnly ||
		proposal.Use != "historical_reference" || proposal.InputSHA256 != Hash(string(input)) ||
		proposal.SourceSHA256 != selected.ContentDigest || proposal.ProposedSource != expected {
		t.Fatal("organizer did not receive the complete selected revision and proposal-only provenance")
	}
	after, err := s.Snapshot(ctx, owner)
	if err != nil || !reflect.DeepEqual(before, after) || after.Initialization.ApprovedVersion != 0 ||
		len(after.Tasks) != 0 || len(after.Runs) != 0 || len(after.PlanningRuns) != 0 {
		t.Fatalf("proposal construction changed Center state: %v", err)
	}
	t.Logf("formatter received %d bytes (sha256 %s), acceptance begins after %d characters, mode %s",
		len(input), proposal.InputSHA256, utf8.RuneCountInString(prefix), proposal.Use)
}

func TestDocsInputRejectsUnavailableOrWrongSelection(t *testing.T) {
	s, owner, _ := initFixture(t)
	body := strings.Repeat("固定材料。\n", 120) + v1Acceptance
	requirement, selected := selectDocsInputFixture(t, s, owner, body)
	wrongDigest := selected
	wrongDigest.ContentDigest = strings.Repeat("e", 64)
	wrongScope := selected
	wrongScope.ScopeDigest = initializationSourceScope("project", "other-storage-epoch")
	for _, test := range []struct {
		name, project string
		source        domain.InitializationRequirementSource
	}{
		{"wrong project", "other-project", selected},
		{"wrong digest", "project", wrongDigest},
		{"wrong scope", "project", wrongScope},
	} {
		t.Run(test.name, func(t *testing.T) {
			payload, err := readDocsInputFixture(t, s, test.project, test.source)
			if len(payload) != 0 || !errors.Is(err, errDocsRequirementSource) {
				t.Fatalf("rejected selection produced organizer bytes: %v", err)
			}
		})
	}
	if err := s.DB.Update(t.Context(), func(tx *store.Tx) error {
		return tx.Delete("requirement_revision", requirementRevisionID(requirement.ID, selected.ContentRevision))
	}); err != nil {
		t.Fatal(err)
	}
	payload, err := readDocsInputFixture(t, s, "project", selected)
	if len(payload) != 0 || !errors.Is(err, errDocsRequirementSource) {
		t.Fatalf("missing original produced organizer bytes: %v", err)
	}
}
