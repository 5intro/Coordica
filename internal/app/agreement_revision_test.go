package app

import (
	"context"
	"reflect"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestAgreementRevisionPreservesOriginalAndFencesTasks(t *testing.T) {
	ctx := context.Background()
	s, a, _ := initFixture(t)
	requestInit(t, s, a, "existing")
	v := analyzeInit(t, s, a, initResult(t, s, true))
	raw, err := s.ConfirmInitialization(ctx, a, "confirm", domain.InitializationConfirm{ExpectedVersion: v.Version, Digest: v.Digest})
	initial := decodeTest[domain.Initialization](t, raw, err)
	task := domain.Task{ID: "task", Version: 1, State: "ready", ApprovedVersion: 1, AuthorizationVersion: 1, Generation: 0, BaselineVersion: initial.Version, BaselineDigest: initial.Digest}
	if err = s.DB.Update(ctx, func(tx *store.Tx) error { return tx.Put("task", task.ID, task) }); err != nil {
		t.Fatal(err)
	}
	req := domain.AgreementRevisionRequest{ExpectedVersion: initial.Version, Digest: initial.Digest, Baseline: *initial.ApprovedBaseline, Reason: "Refined project convention"}
	req.Baseline.Conventions = "Use smaller modules"
	if _, err = s.ReviseAgreement(ctx, Actor{ID: "node", Role: "node"}, "forbidden", req); err == nil {
		t.Fatal("node revised owner agreement")
	}
	bad := req
	bad.Baseline.AllowedRoots = []string{"."}
	if _, err = s.ReviseAgreement(ctx, a, "widen", bad); err == nil {
		t.Fatal("revision widened scope")
	}
	raw, err = s.ReviseAgreement(ctx, a, "revision", req)
	revised := decodeTest[domain.Initialization](t, raw, err)
	if !reflect.DeepEqual(initial.Result, revised.Result) || revised.ApprovedBaseline.Conventions != req.Baseline.Conventions ||
		revised.Version != initial.Version+1 || revised.Digest == initial.Digest || revised.AgreementRevision.PreviousDigest != initial.Digest {
		t.Fatal("original analysis altered or revision lacks new evidence")
	}
	if err = s.DB.View(ctx, func(tx *store.Tx) error {
		if e := baselineGate(tx, nil, false); e != nil {
			return e
		}
		var got domain.Task
		if e := tx.Get("task", task.ID, &got); e != nil {
			return e
		}
		if got.ApprovedVersion != 0 || got.AuthorizationVersion != 2 || got.HoldReason != "baseline_changed" || got.BaselineDigest != initial.Digest {
			t.Fatal("task authorization not fenced", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReviseAgreement(ctx, a, "stale", req); err == nil {
		t.Fatal("stale revision admitted")
	}
	if _, err = s.ReviseAgreement(ctx, a, "revision", req); err != nil {
		t.Fatal("idempotent receipt failed", err)
	}
	history, err := s.AgreementHistory(ctx, a)
	if err != nil || len(history) != 2 || history[0].Digest != revised.Digest || !reflect.DeepEqual(history[1].Result, initial.Result) {
		t.Fatal(history, err)
	}
	if _, err = s.AgreementHistory(ctx, Actor{ID: "node", Role: "node"}); err == nil {
		t.Fatal("node read owner private history")
	}
}
