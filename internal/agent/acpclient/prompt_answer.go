package acpclient

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
)

const maxPromptAnswerBytes = 64 << 10

// PreflightTextPrompt validates explicit input before a caller claims durable
// work without a native session ID. Reserve the largest request ID and the
// longest ID using a character that JSON escapes to six bytes.
func PreflightTextPrompt(text string) error {
	if !validPromptText(text) || len(encodeTextPrompt(math.MaxInt64, strings.Repeat("<", maxSessionIDBytes), text)) > maxFrameBytes {
		return ErrInvalidPrompt
	}
	return nil
}

type promptAnswer struct {
	text           []byte
	overflow       bool
	releaseUpdates bool
}

// PromptTextAnswer sends one explicit text prompt and collects the validated
// agent message chunks before its correlated end_turn response. Only use it
// for the sole prompt in a fresh ACP launch: updates identify the session,
// while ACP v1 does not identify the prompt that produced a chunk.
func (s Session) PromptTextAnswer(ctx context.Context, text string) (PromptResult, string, error) {
	return s.promptTextAnswer(ctx, text, promptAnswer{})
}

// PromptTextAnswerAndReleaseUpdates consumes validated metadata in the read
// loop for the one explicit prompt of an otherwise unused session. The
// bounded answer is returned at end_turn. Updates outside the prompt still
// use the regular capture queue.
func (s Session) PromptTextAnswerAndReleaseUpdates(ctx context.Context, text string) (PromptResult, string, error) {
	return s.promptTextAnswer(ctx, text, promptAnswer{releaseUpdates: true})
}

func (s Session) promptTextAnswer(ctx context.Context, text string, answer promptAnswer) (PromptResult, string, error) {
	result, err := s.promptText(ctx, text, nil, &answer)
	if err != nil {
		if result.Evidence == "rpc_terminal" && result.StopReason == "end_turn" && !errors.Is(err, ErrOutcomeUnknown) {
			err = errors.Join(ErrOutcomeUnknown, err)
		}
		return result, "", err
	}
	if result.Evidence != "rpc_terminal" || result.StopReason != "end_turn" {
		return result, "", nil
	}
	return result, string(answer.text), nil
}

// recordUpdate keeps validation, capture and local acknowledgement ordered
// on the read loop. The ordinary metadata queue retains its backpressure.
func (p *Peer) recordUpdate(pending *pendingPrompt, fact UpdateFact, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	active := pending != nil && pending.answer != nil && p.err == nil && p.prompt == pending && !pending.received
	if err := p.updates.append(fact, active && pending.answer.releaseUpdates); err != nil {
		return err
	}
	if active {
		pending.answer.capture(text)
	}
	return nil
}

func (answer *promptAnswer) capture(text string) {
	if text == "" || answer.overflow {
		return
	}
	if len(text) > maxPromptAnswerBytes-len(answer.text) {
		answer.text, answer.overflow = nil, true
		return
	}
	answer.text = append(answer.text, text...)
}

func (p *Peer) checkPromptAnswer(answer *promptAnswer) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.updates.mu.Lock()
	defer p.updates.mu.Unlock()
	if p.err != nil || p.updates.gap {
		return errors.Join(ErrOutcomeUnknown, errors.New("ACP answer capture lost continuity"))
	}
	if answer.overflow {
		return errors.Join(ErrOutcomeUnknown, errors.New("ACP answer exceeds the text limit"))
	}
	if len(bytes.TrimSpace(answer.text)) == 0 {
		return errors.Join(ErrOutcomeUnknown, errors.New("ACP prompt ended without answer text"))
	}
	return nil
}
