package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"time"

	"coordica/internal/store"
)

// CommandTurn is handed to the original port only. An old callback cannot be
// reconstructed from a record, even when a new process reuses every wire ID.
type CommandTurn struct {
	reviews    *CommandReviews
	ctx        context.Context
	credential Credential
	binding    Binding
	runVersion int64
	claim      TurnResult

	request CommandReview
	active  func() bool
	enqueue func(string) error
}

func (t *CommandTurn) Matches(b Binding) bool {
	return t != nil && t.reviews != nil && t.ctx.Err() == nil && t.binding == b
}

func (t *CommandTurn) authorize(tx *store.Tx, cred Credential) error {
	p := t.reviews.producer
	b, run, err := p.turnBinding(tx, cred, TurnRunRequest{BindingID: t.binding.ID, Generation: t.binding.Generation, ExpectedVersion: t.binding.Version})
	if err != nil {
		return err
	}
	if err = commandAuthority(tx, cred, b); err != nil {
		return err
	}
	if b != t.binding || run.Version != t.runVersion || t.ctx.Err() != nil {
		return ErrConflict
	}
	var current TurnResult
	if err = tx.Get(kindTurnResult, turnResultKey(b.ID, 1), &current); err != nil {
		return err
	}
	if current != t.claim || current.Status != "pending" {
		return ErrConflict
	}
	return nil
}

func commandID(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || len(raw) > 512 || !json.Valid(raw) {
		return nil
	}
	if raw[0] == '"' {
		var id string
		if json.Unmarshal(raw, &id) != nil || !identifier(id, 512) {
			return nil
		}
		canonical, _ := json.Marshal(id)
		return canonical
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || string(raw) != strconv.FormatInt(n, 10) {
		return nil
	}
	return bytes.Clone(raw)
}

// Publish is non-interactive. The two callbacks must only inspect the original
// target and enqueue in memory, never wait for transport I/O or a user.
func (t *CommandTurn) Publish(ctx context.Context, offer CommandOffer, active func() bool, enqueue func(string) error) error {
	if t == nil || t.reviews == nil || ctx == nil || active == nil || enqueue == nil {
		return ErrInvalid
	}
	offer.NativeRequestID = commandID(offer.NativeRequestID)
	if offer.NativeRequestID == nil || !identifier(offer.NativeTurnID, 512) || !identifier(offer.ItemID, 512) ||
		offer.ProcessID <= 0 || offer.Command == "" || offer.Directory == "" || len(offer.Command) > 4096 || len(offer.Directory) > 4096 {
		return ErrInvalid
	}
	c := t.reviews
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.request.ID != "" || c.live != nil || !active() {
		return ErrConflict
	}
	id, err := freshID("review")
	if err != nil {
		return err
	}
	b := t.binding
	deadline, _ := t.ctx.Deadline()
	r := CommandReview{ID: id, Version: 1, State: "pending", CommandOffer: offer, ExpiresAt: deadline.UTC(),
		BindingID: b.ID, BindingGeneration: b.Generation, OwnerID: b.OwnerID, OpenCommandID: b.CommandID,
		TaskID: b.TaskID, RunID: b.RunID, RunGeneration: b.RunGeneration, AuthorizationVersion: b.AuthorizationVersion, NativeID: b.NativeID}
	r.Digest = commandDigest(r, offer)
	err = c.producer.ledger.db.Update(ctx, func(tx *store.Tx) error {
		if err := t.authorize(tx, t.credential); err != nil {
			return err
		}
		if err := putNew(tx, kindCommandReview, b.ID, r); err != nil {
			return err
		}
		return audit(tx, b.PrincipalID, "command.requested", id)
	})
	if err == nil {
		t.request, t.active, t.enqueue = r, active, enqueue
		c.live = t
	}
	return err
}

// Rebuild the display commitment from the stored identities and volatile
// display text. Mutable response fields never enter the original commitment.
func commandDigest(r CommandReview, display CommandOffer) string {
	r.Version, r.State, r.Digest, r.Decision = 1, "pending", "", ""
	return digest(struct {
		Review             CommandReview
		Command, Directory string
	}{r, display.Command, display.Directory})
}

func (t *CommandTurn) current(r CommandReview) bool {
	return t.request.ID == r.ID && t.request.Digest == r.Digest && t.ctx.Err() == nil &&
		commandDigest(r, t.request.CommandOffer) == r.Digest &&
		time.Now().Before(t.request.ExpiresAt) && t.active != nil && t.active()
}

func (t *CommandTurn) finish(ctx context.Context) error {
	c := t.reviews
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live != t {
		return nil
	}
	c.live, t.enqueue, t.active = nil, nil, nil
	return c.producer.ledger.db.Update(ctx, func(tx *store.Tx) error {
		var r CommandReview
		if err := tx.Get(kindCommandReview, t.binding.ID, &r); err != nil {
			return err
		}
		if r.ID != t.request.ID || r.Digest != t.request.Digest {
			return ErrConflict
		}
		if r.State != "pending" {
			return nil
		}
		r.State, r.Version = "expired", r.Version+1
		if err := tx.Put(kindCommandReview, r.BindingID, r); err != nil {
			return err
		}
		return audit(tx, t.binding.PrincipalID, "command.expired", r.ID)
	})
}
