package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
	"coordica/internal/store"
)

// An independent, finite program check is not another implementation grant.
// It requires a signed-off original source and the previously configured suite.
func (w *Integrator) StartHeldDeliveryVerification(ctx context.Context, a Actor, key, id string, in domain.HeldDeliveryVerificationRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if in.MaxRunSeconds < 1 || in.MaxRunSeconds > domain.MaxRunDurationSeconds || in.BudgetSeconds < in.MaxRunSeconds {
		return nil, domain.Fail("invalid_input", "独立验证需要有限时长与预算")
	}
	action := "task.delivery_verify." + id
	if raw, found, err := replayMutation(ctx, w.Service, a, key, action, in, nil); err != nil || found {
		return raw, err
	}
	raw, err := w.prepareDeliveryResume(ctx, a, "", id, domain.DeliveryResumeRequest{ExpectedVersion: in.ExpectedVersion, SourceRunID: in.SourceRunID, ExpectedHead: in.ExpectedHead}, true, true)
	if err != nil {
		return nil, err
	}
	var preview domain.DeliveryResumePreview
	if err = json.Unmarshal(raw, &preview); err != nil {
		return nil, err
	}
	return w.Service.mutate(ctx, a, key, action, in, func(tx *store.Tx) (any, error) {
		var source domain.Task
		if err := tx.Get("task", id, &source); err != nil {
			return nil, err
		}
		if err := version(source.Version, in.ExpectedVersion); err != nil {
			return nil, err
		}
		if err := heldVerificationIdle(tx, id); err != nil {
			return nil, err
		}
		p, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		r, err := deliverySourceGate(tx, p, source, w.Service.Now(), true)
		if err != nil {
			return nil, err
		}
		o := source.DeliveryOutcome
		main, ok := deliveryFrozenMain(tx, r, *o)
		if !ok || main != preview.FrozenMain || r.Base != preview.WorkInput || o.Head != preview.Head || r.ID != preview.SourceRunID || r.NodeID != preview.OriginalNodeID {
			return nil, domain.Fail("candidate_changed", "原快照授权或材料已变化")
		}
		var suite domain.TestSuite
		if err = tx.Get("test_suite", in.SuiteID, &suite); err != nil {
			return nil, err
		}
		if err = version(suite.Version, in.SuiteVersion); err != nil {
			return nil, err
		}
		if !suite.Enabled || !domain.TestPlatformAllowed(suite, runtime.GOOS) {
			return nil, domain.Fail("conflict", "套件在中心节点不可用")
		}
		t, err := verificationTask(tx, w.Service, domain.VerificationRequest{Commit: o.Head, RequirementIDs: source.RequirementIDs, BudgetSeconds: in.BudgetSeconds, MaxRunSeconds: in.MaxRunSeconds, MaxRetries: 0}, suite)
		if err != nil {
			return nil, err
		}
		t.RequirementIDs = append([]string{}, source.RequirementIDs...)
		t.RequirementRevisions = copyRequirementBindings(source)
		t.AllowedPaths = append([]string{}, source.AllowedPaths...)
		if err = goalGate(tx, &t, false); err != nil {
			return nil, err
		}
		t.Verification.HeldDelivery = &domain.HeldDeliveryVerification{TaskID: id, TaskVersion: source.Version, AuthorizationVersion: source.AuthorizationVersion, SourceRunID: r.ID, OriginalNodeID: r.NodeID, FrozenMain: main, WorkInput: r.Base, Head: o.Head, ArtifactID: o.ArtifactID, MaterializedDigest: preview.MaterializedDigest}
		if err = tx.Put("task", t.ID, t); err != nil {
			return nil, err
		}
		if err = store.PinTestCatalog(tx, t.ID, suite.ID); err != nil {
			return nil, err
		}
		return t, w.Service.audit(tx, a, "tests.held_delivery_requested", t.ID, fmt.Sprintf("%s:%s:%s", id, r.ID, o.Head))
	})
}
func heldVerificationIdle(tx *store.Tx, id string) error {
	tasks, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if t.Verification != nil && t.Verification.HeldDelivery != nil && t.Verification.HeldDelivery.TaskID == id &&
			!domain.TaskFinished(t) && (t.CurrentRunID != "" || (t.State == "ready" && t.HoldReason == "")) {
			return domain.Fail("conflict", "原快照已有等待或执行中的独立验证")
		}
	}
	return nil
}
func heldVerificationAuthority(tx *store.Tx, p domain.Project, t domain.Task, now time.Time) bool {
	if t.Verification == nil || t.Verification.HeldDelivery == nil {
		return true
	}
	b := t.Verification.HeldDelivery
	var source domain.Task
	if tx.Get("task", b.TaskID, &source) != nil || source.Version != b.TaskVersion || source.AuthorizationVersion != b.AuthorizationVersion || t.Verification.Commit != b.Head ||
		!sameStrings(source.AllowedPaths, t.AllowedPaths) {
		return false
	}
	r, err := deliverySourceGate(tx, p, source, now, true)
	if err != nil {
		return false
	}
	o := source.DeliveryOutcome
	main, ok := deliveryFrozenMain(tx, r, *o)
	return ok && main == b.FrozenMain && r.ID == b.SourceRunID && r.NodeID == b.OriginalNodeID && r.Base == b.WorkInput && o.Head == b.Head && o.ArtifactID == b.ArtifactID && len(b.MaterializedDigest) == 64
}

func (w *Integrator) heldVerificationWorkspace(ctx context.Context, b domain.HeldDeliveryVerification, work string) error {
	// The exact previously verified input and materialized digest are enough
	// to test this snapshot. No unrelated remote baseline fetch or merge.
	if _, err := gitops.ParseOID(b.FrozenMain); err != nil {
		return err
	}
	var ar domain.Artifact
	if err := w.Service.DB.View(ctx, func(tx *store.Tx) error { return tx.Get("artifact", b.ArtifactID, &ar) }); err != nil {
		return err
	}
	if !updateArtifactIdentityValid(ar, b.SourceRunID) {
		return domain.Fail("candidate_changed", "原材料标识不一致")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.Git.RequireCommit(ctx, w.repo(), gitops.OID(b.FrozenMain)); err != nil {
		return domain.Fail("candidate_changed", "冻结主干材料缺失")
	}
	m, err := w.Git.ImportBundle(ctx, w.repo(), filepath.Join(w.Service.Dir, "artifacts", ar.ID), gitops.OID(b.WorkInput), gitops.OID(b.Head))
	if errors.Is(err, process.ErrTreeNotStopped) {
		return err
	}
	if err != nil || m.SHA256 != ar.SHA256 || m.Bytes != ar.Size {
		return domain.Fail("candidate_changed", "原材料完整性核验失败")
	}
	dir, err := os.MkdirTemp(w.Service.Dir, "held-verification-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err = os.MkdirAll(filepath.Dir(work), 0700); err != nil {
		return err
	}
	bundle := filepath.Join(dir, "input.bundle")
	if _, err = w.Git.CreateSnapshotBundle(ctx, w.repo(), gitops.OID(b.Head), bundle); err != nil {
		return err
	}
	if err = w.Git.CloneSnapshot(ctx, bundle, gitops.OID(b.Head), work); err != nil {
		return err
	}
	digest, err := w.Git.MaterializedDigest(ctx, work, gitops.OID(b.Head))
	if errors.Is(err, process.ErrTreeNotStopped) {
		return err
	}
	if err != nil || digest != b.MaterializedDigest {
		return domain.Fail("candidate_changed", "验证工作区与原固定快照不一致")
	}
	return nil
}
