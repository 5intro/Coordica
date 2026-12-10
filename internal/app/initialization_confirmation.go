package app

import (
	"context"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// InitializationConfirmation reads evidence for the exact current approved
// agreement, independently of the recent audit window.
func (s *Service) InitializationConfirmation(ctx context.Context, a Actor, projectID string, approvedVersion int64, digest string) (domain.Event, error) {
	var receipt domain.Event
	if err := owner(a); err != nil {
		return receipt, err
	}
	err := s.DB.View(ctx, func(tx *store.Tx) error {
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		if project.ID != projectID {
			return domain.ErrNotFound
		}
		current, err := initialization(tx)
		if err != nil {
			return err
		}
		if current.Status != "initialized" || current.ApprovedBaseline == nil || approvedVersion <= 0 ||
			current.Version != approvedVersion || current.ApprovedVersion != approvedVersion ||
			digest == "" || current.ApprovedDigest != digest || current.Digest != digest || initializationDigest(current) != digest {
			return domain.ErrNotFound
		}
		receipt, err = tx.InitializationConfirmation(project.ID, digest)
		return err
	})
	return receipt, err
}
