package app

import (
	"context"
	"encoding/json"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Index only unclaimed preparation leases. Taking a lease permanently removes it
// from the queue, even if its one-time delivery never reaches the original node.
const dshPreparationQueue = "dsh_followup_preparation_queue"

func supportsDSHPreparation(node domain.Node) bool {
	for _, cap := range node.Capabilities {
		if cap.Tool == "dsh" && cap.Available && cap.DSHWorkbenchResume && cap.DSHFollowupPreparation {
			return true
		}
	}
	return false
}

func requireDSHPreparation(tx *store.Tx, id string) error {
	var node domain.Node
	if err := tx.Get("node", id, &node); err != nil {
		return err
	}
	if !supportsDSHPreparation(node) {
		return domain.Fail("conflict", "原 Runner 未启用限时准备第二问")
	}
	return nil
}

func (s *Service) expireDSHPreparations(tx *store.Tx) error {
	ids, err := store.List[string](tx, dshPreparationQueue)
	if err != nil {
		return err
	}
	for _, id := range ids {
		record, err := loadDSHResumeAuthorization(tx, id)
		if err != nil {
			return err
		}
		if record.Followup.State != domain.DSHFollowupPrepareRequested || s.Now().UnixMilli() < record.Followup.ExpiresAtMS {
			continue
		}
		if err := tx.Delete(dshFollowupInputKind, record.Followup.ID); err != nil {
			return err
		}
		record.Followup.State = domain.DSHFollowupTimedOut
		if _, err := s.saveDSHFollowup(tx, Actor{ID: "center"}, "dsh.followup_preparation_expired", record); err != nil {
			return err
		}
	}
	return nil
}

// An acknowledgement records the local receipt. It conveys no authority and
// cannot recover the body. A missing acknowledgement remains indeterminate.
func (s *Service) RecordDSHPreparation(ctx context.Context, a Actor, key, runID string, in domain.DSHFollowupClaim) (json.RawMessage, error) {
	if a.Role != "node" {
		return nil, domain.Fail("forbidden", "需要原配对 Runner")
	}
	var record domain.DSHResumeAuthorization
	check := func(tx *store.Tx) error {
		var err error
		record, err = scopedDSHResume(tx, a, runID)
		if err != nil {
			return err
		}
		f := record.Followup
		if !in.PrepareOnly || f.State != domain.DSHFollowupPrepareTaken || in.Evidence != record.Evidence ||
			f.ID != in.ConfirmationID || f.InputSHA256 != in.InputSHA256 || s.Now().UnixMilli() >= f.ExpiresAtMS {
			return domain.Fail("conflict", "需要有效时限内的原领取及本机准备回执")
		}
		if err := requireDSHPreparation(tx, a.NodeID); err != nil {
			return err
		}
		return checkDSHFollowupResources(tx, record)
	}
	return s.mutateWithCheck(ctx, a, key, "dsh.followup_prepare_receipt."+runID, in, check, func(tx *store.Tx) (any, error) {
		record.Followup.State = domain.DSHFollowupPrepared
		return s.saveDSHFollowup(tx, a, "dsh.followup_prepared_no_send", record)
	})
}
