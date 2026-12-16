package runtimecodex

import (
	"bytes"
	"context"
	"time"

	"coordica/internal/agent/appserver"
	"coordica/internal/runtime"
)

func commandReviewEnabled(config runtime.BindingConfig, native appserver.Config) bool {
	return native.Experimental && config.ApprovalsReviewer == "user" &&
		config.ApprovalPolicy == "untrusted" && config.Sandbox == "read-only"
}

// RunReviewedCommand is available only to the holder of the live turn claim.
// The command itself must arrive from the pinned peer, not the caller.
func (p *Port) RunReviewedCommand(ctx context.Context, binding runtime.Binding, text string,
	review *runtime.CommandTurn,
) (runtime.TerminalTurn, error) {
	if ctx == nil || review == nil || !commandReviewEnabled(binding.Config, p.native) || !review.Matches(binding) {
		return unknownTurn(""), runtime.ErrForbidden
	}
	return p.runText(ctx, binding, text, review)
}

// Keep at most one early callback until turn/start has disclosed the native
// turn ID. A second request is out of scope even after the first was consumed.
func (c *turnCapture) captureCommand(frame appserver.Frame) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.active
	if a == nil || a.command == nil || a.signaled {
		return
	}
	if a.requested {
		a.overflow = true
		a.signal()
		return
	}
	a.requested = true
	a.command <- frame // One sender, one slot, never reused.
}

func (p *Port) publishCommand(ctx context.Context, binding runtime.Binding, attempt *turnAttempt,
	turn appserver.Turn, frame appserver.Frame, review *runtime.CommandTurn,
) error {
	select {
	case <-attempt.settled:
		return nil // Already terminal or fenced, even if the frame arrived first.
	default:
	}
	command, err := turn.CommandReview(frame)
	if err != nil {
		return err
	}
	offer := runtime.CommandOffer{
		NativeRequestID: command.NativeRequestID, NativeTurnID: turn.ID(), ItemID: command.ItemID,
		Command: command.Command, Directory: command.Directory, ProcessID: command.ProcessID,
	}
	// Neither callback may wait for the supervisor or write to the process.
	// The typed peer checks the exact live request again while queueing.
	check := func(enqueue bool, decision string) error {
		if !p.mu.TryLock() {
			return appserver.ErrStaleRequest
		}
		defer p.mu.Unlock()
		if !p.readyBinding(binding) {
			return appserver.ErrStaleRequest
		}
		capture := &p.slot.turns
		capture.mu.Lock()
		defer capture.mu.Unlock()
		deadline, _ := ctx.Deadline()
		if capture.active != attempt || capture.ended || attempt.signaled || attempt.evidence.failed || attempt.initialStatus != "inProgress" ||
			attempt.nativeID != turn.ID() || ctx.Err() != nil || p.lifetime.Err() != nil ||
			!time.Now().Before(deadline) || !command.Active() {
			return appserver.ErrStaleRequest
		}
		if !enqueue {
			return nil
		}
		receipt, err := command.Decide(decision)
		if err != nil {
			return err
		}
		if receipt.Disposition != "queued" || !bytes.Equal(receipt.RequestID, offer.NativeRequestID) {
			return runtime.ErrOutcomeUnknown
		}
		return nil
	}
	return review.Publish(ctx, offer, func() bool { return check(false, "") == nil }, func(decision string) error {
		return check(true, decision)
	})
}
