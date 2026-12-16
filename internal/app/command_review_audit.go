package app

import (
	"context"
	"regexp"

	"coordica/internal/domain"
	"coordica/internal/store"
)

var reviewAuditID = regexp.MustCompile(`^review_[0-9a-f]{32}$`)

// ReadCommandReviewAudit reads the same redacted facts available in Owner export.
// A Center Owner has no implicit runtime grant. Never look up a binding,
// decision payload, native command or a separate runtime database here.
func ReadCommandReviewAudit(ctx context.Context, s *Service, a Actor, id string) ([]domain.Event, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if !reviewAuditID.MatchString(id) {
		return nil, domain.ErrNotFound
	}
	var events []domain.Event
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		var err error
		events, err = tx.CommandReviewAudit(id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(events) == 0 || len(events) > 2 || events[0].Kind != "runtime.command.requested" {
		return nil, domain.ErrNotFound
	}
	for _, e := range events {
		if e.ObjectID != id || e.Actor == "" || e.Actor != events[0].Actor || e.Detail != "" || e.Time.IsZero() {
			return nil, domain.ErrNotFound
		}
	}
	if len(events) == 2 && events[1].Kind != "runtime.command.decision_recorded" && events[1].Kind != "runtime.command.expired" {
		return nil, domain.ErrNotFound
	}
	return events, nil
}
