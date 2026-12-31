package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/nodedelivery"
	"coordica/internal/store"
)

func TestNodeDeliveryUsesFixedSuiteOutputPlan(t *testing.T) {
	ctx := context.Background()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	checks := []domain.Check{{Name: "baseline", Command: python, Args: []string{"-B", "-c", "print('baseline passed')"}, TimeoutSeconds: 10}}
	suite := domain.TestSuite{
		ID: "generated", Name: "Generated disposable outputs", Stage: "merge", Enabled: true, MatchPaths: []string{"src/**"},
		OutputPaths: []string{"suite-cache/**", "per-check.txt"},
		Checks:      []domain.Check{{Name: "write", Command: python, Args: []string{"-B", "-c", "import pathlib; p=pathlib.Path('suite-cache'); p.mkdir(); (p/'result.txt').write_text('ok'); pathlib.Path('per-check.txt').write_text('ok')"}, TimeoutSeconds: 10, OutputPaths: []string{"per-check.txt"}}},
	}
	f, h := nodeDeliveryFixtureWithPlan(t, checks, &suite)
	candidate := f.candidate(t)
	if candidate.CheckPlan == nil || !slices.Contains(candidate.CheckPlan.OutputPaths, "suite-cache/**") || !slices.Contains(candidate.CheckPlan.OutputPaths, "per-check.txt") {
		t.Fatal("fixture lacks actual fixed suite outputs", candidate.CheckPlan)
	}
	local, g := localDelivery(t, f, h)
	if !slices.Equal(g.SuiteOutputPaths, []string{"suite-cache/**"}) {
		t.Fatal("missing or duplicated fixed suite authority", g.SuiteOutputPaths)
	}
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip nodedelivery.Grant
	if err = json.Unmarshal(raw, &roundtrip); err != nil || !reflect.DeepEqual(*g, roundtrip) {
		t.Fatal("fixed grant serialization changed authority", err)
	}
	for _, paths := range [][]string{nil, {}, {"**"}, {"suite-cache/**", "other.txt"}} {
		changed := *g
		changed.SuiteOutputPaths = paths
		if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: changed, Action: "test"}); err == nil {
			t.Fatalf("changed/legacy grant accepted: %+v", paths)
		}
	}
	// Also model a genuinely persisted old binding that predates the new
	// field. It matches its own journal but not the fresh fixed contract.
	var binding nodeDeliveryBinding
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error {
		if e := tx.Get("node_delivery", g.TaskID, &binding); e != nil {
			return e
		}
		legacy := binding
		legacy.Grant.SuiteOutputPaths = nil
		return tx.Put("node_delivery", g.TaskID, legacy)
	}); err != nil {
		t.Fatal(err)
	}
	legacy := *g
	legacy.SuiteOutputPaths = nil
	if err = f.s.AuthorizeNodeDelivery(ctx, f.node, NodeDeliveryOperation{Grant: legacy, Action: "test"}); err == nil {
		t.Fatal("persisted old grant gained new suite output authority")
	}
	if err = f.s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("node_delivery", g.TaskID, binding) }); err != nil {
		t.Fatal(err)
	}
	receipt, err := local.Advance(ctx, *g)
	if err != nil || receipt.Stage != "branch_pending" || receipt.Evidence == nil || !domain.ChecksPassed(g.Checks, receipt.Evidence.Checks) {
		t.Fatal("actual local checks rejected declared suite output", receipt, err)
	}
	if b, e := os.ReadFile(filepath.Join(local.WorkDir, "suite-cache", "result.txt")); e != nil || string(b) != "ok" {
		t.Fatal("missing actual output", e)
	}
	if err = f.s.ReceiveNodeDelivery(ctx, f.node, receipt); err != nil {
		t.Fatal("authorized receipt not accepted", err)
	}
}

func TestNodeDeliveryLegacyGrantWithoutAdditionalSuiteOutputs(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	checks := []domain.Check{{Name: "legacy-check", Command: python, Args: []string{"-B", "-c", "import pathlib; pathlib.Path('check-only.txt').write_text('ok')"}, TimeoutSeconds: 10, OutputPaths: []string{"check-only.txt"}}}
	f, h := nodeDeliveryFixtureWithChecks(t, checks)
	local, g := localDelivery(t, f, h)
	if g.SuiteOutputPaths != nil {
		t.Fatal("empty extension must remain nil")
	}
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["SuiteOutputPaths"]; ok {
		t.Fatal("legacy-incompatible empty extension")
	}
	var decoded nodedelivery.Grant
	if err = json.Unmarshal(raw, &decoded); err != nil || !reflect.DeepEqual(*g, decoded) {
		t.Fatal("nil compatibility", err)
	}
	if err = f.s.AuthorizeNodeDelivery(context.Background(), f.node, NodeDeliveryOperation{Grant: decoded, Action: "test"}); err != nil {
		t.Fatal("legacy grant without added authority refused", err)
	}
	receipt, err := local.Advance(context.Background(), decoded)
	if err != nil || receipt.Stage != "branch_pending" {
		t.Fatal("legacy per-check outputs no longer accepted", err)
	}
}
