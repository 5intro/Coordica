package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/store"
)

type commandPortFixture struct {
	countedBindingPort
	entered   chan struct{}
	failQueue atomic.Bool
	open      atomic.Bool
	responses atomic.Int32
}

func (p *commandPortFixture) RunReviewedCommand(ctx context.Context, b Binding, _ string, turn *CommandTurn) (TerminalTurn, error) {
	if !turn.Matches(b) {
		return TerminalTurn{}, ErrForbidden
	}
	offer := CommandOffer{NativeRequestID: json.RawMessage(`"7"`), NativeTurnID: "t1", ItemID: "i1", ProcessID: 50,
		Command: "fixture-command-untouched", Directory: "fixture-private-directory"}
	enqueue := func(_ string) error {
		p.responses.Add(1)
		if p.failQueue.Load() {
			return ErrOutcomeUnknown
		}
		return nil
	}
	if err := turn.Publish(ctx, offer, p.open.Load, enqueue); err != nil {
		return TerminalTurn{}, err
	}
	if err := turn.Publish(ctx, offer, p.open.Load, enqueue); !errors.Is(err, ErrConflict) {
		return TerminalTurn{}, ErrInvalid
	}
	close(p.entered)
	<-ctx.Done()
	return TerminalTurn{NativeTurnID: offer.NativeTurnID}, ErrOutcomeUnknown
}

func reviewedBinding(t *testing.T, actions ...Action) (ledgerFixture, *BindingProducer, Binding, *commandPortFixture) {
	t.Helper()
	port := &commandPortFixture{entered: make(chan struct{})}
	port.open.Store(true)
	f, old, task, run := bindingFixture(t, port, actions...)
	if _, err := NewCommandReviews(old); !errors.Is(err, ErrForbidden) {
		t.Fatal("ordinary binding accepted review")
	}
	cfg := old.config
	cfg.ApprovalPolicy, cfg.ApprovalsReviewer = "untrusted", "user"
	p, err := NewBindingProducer(f.db, cfg, port)
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Produce(t.Context(), f.cred, prepareFixture(t, f, p, task, run).ID)
	if err != nil {
		t.Fatal(err)
	}
	return f, p, b, port
}

type commandCase struct {
	ledgerFixture
	port       *commandPortFixture
	controller *CommandReviews
	req        CommandReview
	answer     CommandDecision
	stop       func()
}

func openCommand(t *testing.T) commandCase {
	t.Helper()
	f, p, b, port := reviewedBinding(t, StartTurn, ReviewCommand)
	c, err := NewCommandReviews(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan error, 1)
	go func() {
		_, err := c.RunTextTurn(ctx, f.cred, turnFixtureRequest(b, 1, "prompt"))
		done <- err
	}()
	stop := func() {
		cancel()
		if err := <-done; !errors.Is(err, ErrOutcomeUnknown) {
			t.Errorf("missing terminal evidence: %v", err)
		}
	}
	select {
	case err := <-done:
		cancel()
		t.Fatalf("turn exited before request: %v", err)
	case <-ctx.Done():
		cancel()
		t.Fatal(ctx.Err())
	case <-port.entered:
	}
	closeTurn := sync.OnceFunc(stop)
	t.Cleanup(closeTurn)
	r, err := c.Read(ctx, f.cred, b.ID)
	if err != nil || r.State != "pending" || r.Command == "" || r.OpenCommandID != b.CommandID || r.AuthorizationVersion != b.AuthorizationVersion {
		t.Fatal(r, err)
	}
	decision := CommandDecision{Key: "manual", ID: r.ID, BindingID: r.BindingID, ExpectedVersion: r.Version,
		Generation: r.BindingGeneration, Digest: r.Digest, Decision: "accept"}
	return commandCase{f, port, c, r, decision, closeTurn}
}

func TestCommandReviewRequiresSeparateGrantAndTurn(t *testing.T) {
	f, p, b, port := reviewedBinding(t, StartTurn)
	ctx := t.Context()
	request := turnFixtureRequest(b, 1, "prompt")
	if _, err := p.RunTextTurn(ctx, f.cred, request); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	c, err := NewCommandReviews(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunTextTurn(ctx, f.cred, request); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	request.Ordinal = 2
	if _, err := c.RunTextTurn(ctx, f.cred, request); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if result, err := f.ledger.ReadTurnResults(ctx, f.cred, b.ID); err != nil || len(result) != 0 || port.responses.Load() != 0 {
		t.Fatal(result, err)
	}
}

func TestCommandReviewOneRecordedChoice(t *testing.T) {
	f := openCommand(t)
	ctx := t.Context()
	for _, modify := range []func(*CommandDecision){
		func(d *CommandDecision) { d.ExpectedVersion++ },
		func(d *CommandDecision) { d.Generation++ },
		func(d *CommandDecision) { d.ID = "other" },
		func(d *CommandDecision) { d.Digest = strings.Repeat("0", 64) },
		func(d *CommandDecision) { d.Decision = "acceptForSession" },
		func(d *CommandDecision) { d.Decision = "cancel" },
	} {
		wrong := f.answer
		modify(&wrong)
		if _, err := f.controller.Decide(ctx, f.cred, wrong); err == nil || f.port.responses.Load() != 0 {
			t.Fatalf("invalid decision %+v entered queue", wrong)
		}
	}
	other := f.config
	other.ID = "another-owner"
	if _, err := f.manager.ConfigureGrant(ctx, other, 0); err != nil {
		t.Fatal(err)
	}
	foreign := Credential{PrincipalID: other.ID, Token: other.Token}
	if _, err := f.controller.Read(ctx, foreign, f.req.BindingID); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := f.controller.Decide(ctx, foreign, f.answer); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for _, choice := range []string{"accept", "decline"} {
		go func() {
			d := f.answer
			d.Key, d.Decision = choice, choice
			_, err := f.controller.Decide(ctx, f.cred, d)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), ErrConflict) || f.port.responses.Load() != 1 {
		t.Fatal(first, second)
	}
	r, err := f.controller.Read(ctx, f.cred, f.req.BindingID)
	if err != nil || r.State != "delivery_unknown" || r.Command != "" || r.Version != 2 {
		t.Fatal(r, err)
	}
	d := f.answer
	d.Key, d.Decision = r.Decision, r.Decision
	if _, err := f.controller.Decide(ctx, f.cred, d); err != nil {
		t.Fatal(err)
	}
	if d.Decision == "accept" {
		d.Decision = "decline"
	} else {
		d.Decision = "accept"
	}
	if _, err := f.controller.Decide(ctx, f.cred, d); err == nil || f.port.responses.Load() != 1 {
		t.Fatal(err)
	}
	f.assertDecisionRecord(t, r)
}

func (f commandCase) assertDecisionRecord(t *testing.T, r CommandReview) {
	t.Helper()
	if err := f.db.View(t.Context(), func(tx *store.Tx) error {
		var raw json.RawMessage
		if err := tx.Get(kindCommandReview, r.BindingID, &raw); err != nil {
			return err
		}
		if strings.Contains(string(raw), f.req.Command) || strings.Contains(string(raw), f.req.Directory) {
			t.Error("private display material persisted")
		}
		events, err := tx.Events(20)
		decisions := 0
		for _, e := range events {
			if e.Kind == "runtime.command.decision_recorded" && e.ObjectID == r.ID {
				decisions++
			}
		}
		if decisions != 1 {
			t.Errorf("decisions %d", decisions)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCommandReviewRejectsStaleAuthority(t *testing.T) {
	for _, cause := range []string{"revoked", "retired", "resolved", "expired", "run advanced", "other producer"} {
		t.Run(cause, func(t *testing.T) {
			f := openCommand(t)
			ctx := t.Context()
			c := f.controller
			var err error
			switch cause {
			case "revoked":
				f.config.Enabled = false
				_, err = f.manager.ConfigureGrant(ctx, f.config, f.req.AuthorizationVersion)
			case "retired":
				_, err = f.manager.ConfigureInstance(ctx, Instance{ID: f.target.InstanceID, ApplicationID: f.config.ApplicationID,
					Harness: "codex", NodeID: f.target.NodeID, ConfigRef: "new", Support: "unknown", Enabled: true}, 1)
			case "resolved":
				f.port.open.Store(false)
			case "expired":
				f.stop()
			case "run advanced":
				err = f.db.Update(ctx, func(tx *store.Tx) error {
					var r Run
					if err := tx.Get(kindRun, f.req.RunID, &r); err != nil {
						return err
					}
					r.Generation++
					return tx.Put(kindRun, r.ID, r)
				})
			case "other producer":
				p, e := NewBindingProducer(f.db, c.producer.config, f.port)
				if e != nil {
					t.Fatal(e)
				}
				c, err = NewCommandReviews(p)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Decide(ctx, f.cred, f.answer); err == nil || f.port.responses.Load() != 0 {
				t.Fatal("stale decision reached queue", err)
			}
			if r, err := c.Read(ctx, f.cred, f.req.BindingID); err == nil && (r.State == "pending" || r.Decision != "" || r.Command != "") {
				t.Fatal("stale live view", r)
			}
		})
	}
}

func TestCommandReviewQueueErrorNeverRedelivers(t *testing.T) {
	f := openCommand(t)
	ctx := t.Context()
	f.port.failQueue.Store(true)
	if _, err := f.controller.Decide(ctx, f.cred, f.answer); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatal(err)
	}
	f.stop()
	reopenFixture(t, &f.ledgerFixture)
	p, err := NewBindingProducer(f.db, f.controller.producer.config, f.port)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCommandReviews(p)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Read(ctx, f.cred, f.req.BindingID)
	if err != nil || r.State != "delivery_unknown" || r.ID != f.req.ID || r.Decision != f.answer.Decision || r.Command != "" {
		t.Fatal(r, err)
	}
	replayed, err := c.Decide(ctx, f.cred, f.answer)
	if err != nil || replayed.State != r.State || replayed.ID != r.ID || replayed.Version != r.Version {
		t.Fatal(replayed, err)
	}
	other := f.answer
	other.Key = "retry"
	if _, err := c.Decide(ctx, f.cred, other); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	f.config.Enabled = false
	if _, err := f.manager.ConfigureGrant(ctx, f.config, r.AuthorizationVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Decide(ctx, f.cred, f.answer); !errors.Is(err, ErrForbidden) || f.port.responses.Load() != 1 {
		t.Fatal("revoked replay or duplicate delivery", err, f.port.responses.Load())
	}
}
