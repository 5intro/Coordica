package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestFormalHistoryPreservesOriginalAndRejectsForeignRun(t *testing.T) {
	db, e := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	failure := &domain.NodeFormalObservation{Source: "task", Stage: "formal_command", EvidenceSource: "command_event", Code: "windows_helper_init_failed", ObservedAt: now, RunID: "run_original"}
	later := &domain.NodeFormalObservation{Source: "diagnostic", Stage: "formal_verification", EvidenceSource: "formal_probe", Code: "formal_command_unverified", ObservedAt: now.Add(time.Minute), TreeStopped: true}
	node := domain.Node{ID: "node_a"}
	if e = db.Update(context.Background(), func(tx *store.Tx) error {
		if e := tx.Put("run", failure.RunID, domain.Run{ID: failure.RunID, NodeID: node.ID, Kind: "implement", Tool: "codex"}); e != nil {
			return e
		}
		if e := mergeNodeFormalHistory(tx, &node, []domain.NodeFormalHistory{{Role: "implement", LastTaskFailure: failure}}, now); e != nil {
			return e
		}
		if e := mergeNodeFormalHistory(tx, &node, []domain.NodeFormalHistory{{Role: "implement", LastDiagnostic: later}}, now.Add(time.Minute)); e != nil {
			return e
		}
		if e := mergeNodeFormalHistory(tx, &node, nil, now.Add(time.Minute)); e != nil {
			return e
		}
		old := *later
		old.ObservedAt = now
		old.Code = "unknown"
		if e := mergeNodeFormalHistory(tx, &node, []domain.NodeFormalHistory{{Role: "implement", LastDiagnostic: &old}}, now.Add(time.Minute)); e != nil {
			return e
		}
		wrong := *failure
		wrong.RunID = "run_other"
		if e := tx.Put("run", wrong.RunID, domain.Run{ID: wrong.RunID, NodeID: "node_b", Kind: "implement", Tool: "codex"}); e != nil {
			return e
		}
		if e := mergeNodeFormalHistory(tx, &node, []domain.NodeFormalHistory{{Role: "implement", LastTaskFailure: &wrong}}, now.Add(time.Minute)); e == nil {
			t.Fatal("foreign history accepted")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if len(node.FormalHistory) != 1 || node.FormalHistory[0].LastTaskFailure.RunID != "run_original" || node.FormalHistory[0].LastDiagnostic.Code != "formal_command_unverified" {
		t.Fatal(node.FormalHistory)
	}
}
