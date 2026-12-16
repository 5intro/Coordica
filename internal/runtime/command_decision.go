package runtime

import (
	"context"
	"errors"

	"coordica/internal/store"
)

// Decide consumes one version. The decision, audit/outbox and replay receipt
// commit together before the first possible send. Neither queue admission nor
// serverRequest/resolved acknowledges the effect, so the durable disposition
// remains delivery_unknown even if this process dies before enqueueing.
func (c *CommandReviews) Decide(ctx context.Context, cred Credential, in CommandDecision) (CommandReview, error) {
	if c == nil || c.producer == nil || ctx == nil || !identifier(in.ID, 128) || !identifier(in.BindingID, 128) ||
		in.Generation < 1 || in.ExpectedVersion < 1 || len(in.Digest) != 64 || in.Decision != "accept" && in.Decision != "decline" {
		return CommandReview{}, ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var original CommandReview
	claimed := false
	receipt, err := mutate(c.producer.ledger, ctx, cred, ReviewCommand, in.Key, "command.decision_recorded", in,
		func(tx *store.Tx, _ Grant) (err error) {
			original, err = c.original(tx, cred, in.BindingID)
			return err
		}, func(tx *store.Tx, _ Grant) (CommandReview, string, bool, error) {
			if original.ID != in.ID || original.Version != in.ExpectedVersion || original.BindingGeneration != in.Generation ||
				original.Digest != in.Digest || original.State != "pending" || c.live == nil || !c.live.current(original) {
				return CommandReview{}, "", false, ErrConflict
			}
			if err := c.live.authorize(tx, cred); err != nil {
				return CommandReview{}, "", false, err
			}
			original.Version++
			original.State, original.Decision = "delivery_unknown", in.Decision
			claimed = true
			return original, original.ID, true, tx.Put(kindCommandReview, in.BindingID, original)
		})
	if err != nil || !claimed {
		return receipt, err
	}

	// Only the winner can use this process-local capability. Serialize the
	// final authority check and non-blocking memory queue with local revocation.
	// The transport writer performs all actual I/O independently.
	err = c.producer.ledger.db.View(ctx, func(tx *store.Tx) error {
		if err := c.live.authorize(tx, cred); err != nil {
			return err
		}
		if ctx.Err() != nil || !c.live.current(receipt) {
			return ErrConflict
		}
		return c.live.enqueue(in.Decision)
	})
	if err != nil {
		return CommandReview{}, errors.Join(ErrOutcomeUnknown, err)
	}
	return receipt, nil
}
