package app

import (
	"bytes"
	"context"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// RetireClaim atomically seals the original claim key and exact request with
// a null assignment only if no assignment has already been committed. A
// delayed claim must then replay null (or be rejected by its normal checks),
// never create work after the Runner has accepted a safe shutdown. Retiring
// a real claim receipt is forbidden, even if the project is now paused.
func (s *Service) RetireClaim(ctx context.Context, a Actor, key string, req domain.ClaimRequest) (domain.ClaimRetirement, error) {
	var receipt domain.ClaimRetirement
	if a.Role != "node" {
		return receipt, domain.Fail("forbidden", "需要本机节点权限")
	}
	if err := domain.ValidateCapabilities(req.Capabilities); err != nil {
		return receipt, err
	}
	digest, err := mutationDigest(key, "run.claim", req)
	if err != nil {
		return receipt, err
	}
	err = s.DB.Update(ctx, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, a); err != nil {
			return err
		}
		raw, ok, err := tx.Replay(a.ID, key, digest)
		if err != nil {
			return err
		}
		if ok {
			if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return domain.Fail("conflict", "原领取已产生执行回执，不能关闭")
			}
		} else {
			if err = tx.Remember(a.ID, key, digest, nil); err != nil {
				return err
			}
			if err = s.audit(tx, a, "run.claim.retired", a.NodeID, "original pending claim sealed without assignment"); err != nil {
				return err
			}
		}
		receipt = domain.ClaimRetirement{Key: key, State: "sealed_no_assignment"}
		return nil
	})
	return receipt, err
}
