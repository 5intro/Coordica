package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"coordica/internal/store"
)

const kindCommandReview = "runtime.command-review"

// Only an explicitly configured host can supply this port. Neither a planning
// decision nor a session grant enables command approval.
type commandReviewPort interface {
	RunReviewedCommand(context.Context, Binding, string, *CommandTurn) (TerminalTurn, error)
}

// CommandOffer comes only from the verified port. The complete display strings
// are private to the original live request. Store only their bound digest.
type CommandOffer struct {
	NativeRequestID json.RawMessage `json:"native_request_id"`
	NativeTurnID    string          `json:"native_turn_id"`
	ItemID          string          `json:"item_id"`
	ProcessID       int             `json:"process_id"`
	Command         string          `json:"-"`
	Directory       string          `json:"-"`
}

type CommandReview struct {
	CommandOffer
	ID                   string          `json:"id"`
	Version              int64           `json:"version"`
	TaskID               string          `json:"task_id"`
	RunID                string          `json:"run_id"`
	RunGeneration        int64           `json:"run_generation"`
	BindingID            string          `json:"binding_id"`
	BindingGeneration    int64           `json:"binding_generation"`
	OwnerID              string          `json:"owner_id"`
	OpenCommandID        string          `json:"open_command_id"`
	AuthorizationVersion int64           `json:"authorization_version"`
	NativeID             NativeSessionID `json:"native_id"`
	ExpiresAt            time.Time       `json:"expires_at"`
	Digest               string          `json:"digest"`
	State                string          `json:"state"`
	Decision             string          `json:"decision,omitempty"`
}

// CommandDecision addresses a displayed request, never a wildcard, a command
// supplied by the caller, or a mutable provider session.
type CommandDecision struct {
	Key, ID, BindingID, Digest, Decision string
	Generation, ExpectedVersion          int64
}

type CommandReviews struct {
	producer *BindingProducer
	port     commandReviewPort
	mu       sync.Mutex
	live     *CommandTurn
}

func NewCommandReviews(p *BindingProducer) (*CommandReviews, error) {
	if p == nil || p.reviews == nil {
		return nil, ErrForbidden
	}
	return p.reviews, nil
}

// One fresh binding, one claimed first turn and at most one request. There is
// no path to an unreviewed second turn or a replacement process in this pilot.
func (c *CommandReviews) RunTextTurn(ctx context.Context, cred Credential, in TurnRunRequest) (TurnResult, error) {
	if c == nil || c.producer == nil || ctx == nil || in.Ordinal != 1 {
		return TurnResult{}, ErrInvalid
	}
	return c.producer.runTextTurn(ctx, cred, in, nil)
}

func (c *CommandReviews) execute(ctx context.Context, cred Credential, b Binding, version int64, claim TurnResult, text string) (TerminalTurn, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	turn := &CommandTurn{reviews: c, ctx: ctx, credential: cred, binding: b, runVersion: version, claim: claim}
	result, err := c.port.RunReviewedCommand(ctx, b, text, turn)
	cancel()
	cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), rpcCleanupTimeout)
	defer done()
	return result, errors.Join(err, turn.finish(cleanup))
}

func commandAuthority(tx *store.Tx, cred Credential, b Binding) error {
	grant, err := authorize(tx, cred, ReviewCommand)
	if err != nil {
		return err
	}
	if grant.ID != b.PrincipalID || grant.Version != b.AuthorizationVersion || grant.ApplicationID != b.ApplicationID {
		return ErrForbidden
	}
	_, err = authorize(tx, cred, Read)
	return err
}

func (c *CommandReviews) original(tx *store.Tx, cred Credential, id string) (CommandReview, error) {
	var r CommandReview
	grant, err := authorize(tx, cred, ReviewCommand)
	if err != nil {
		return r, err
	}
	b, _, _, err := bindingFor(tx, grant, id, false)
	if err != nil {
		return r, err
	}
	if err = commandAuthority(tx, cred, b); err != nil {
		return r, err
	}
	if b.ID != id || b.Config != c.producer.config {
		return r, ErrForbidden
	}
	if err = tx.Get(kindCommandReview, id, &r); err != nil {
		return CommandReview{}, err
	}
	if r.BindingID != id || r.BindingGeneration != b.Generation || r.RunID != b.RunID || r.RunGeneration != b.RunGeneration ||
		r.TaskID != b.TaskID || r.NativeID != b.NativeID || r.AuthorizationVersion != b.AuthorizationVersion ||
		r.OwnerID != b.OwnerID || r.ID == "" || r.Digest == "" {
		return CommandReview{}, ErrConflict
	}
	return r, nil
}

// Read never creates a send capability. After a crash an unanswered request is
// effectively expired even if its durable last observation was still pending.
func (c *CommandReviews) Read(ctx context.Context, cred Credential, bindingID string) (CommandReview, error) {
	if c == nil || c.producer == nil || ctx == nil || !identifier(bindingID, 128) {
		return CommandReview{}, ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var r CommandReview
	err := c.producer.ledger.db.View(ctx, func(tx *store.Tx) error {
		var err error
		r, err = c.original(tx, cred, bindingID)
		if err != nil || r.State != "pending" {
			return err
		}
		if c.live == nil || !c.live.current(r) {
			r.State = "expired"
			return nil
		}
		if err = c.live.authorize(tx, cred); err != nil {
			return err
		}
		r.Command, r.Directory = c.live.request.Command, c.live.request.Directory
		return nil
	})
	if err != nil {
		return CommandReview{}, err
	}
	return r, nil
}
