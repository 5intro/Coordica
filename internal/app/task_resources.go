package app

import (
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// Check the same dependency and hot-resource facts for a normal grant and
// for a non-executing input handoff. Reading availability reserves nothing.
func taskResourcesAvailable(tx *store.Tx, task domain.Task) (bool, error) {
	for _, id := range task.Dependencies {
		var dep domain.Task
		if err := tx.Get("task", id, &dep); err != nil {
			return false, err
		}
		if dep.State != "integrated" && dep.State != "verified" {
			return false, nil
		}
	}
	for _, id := range task.HotResources {
		held, err := hasDSHReservation(tx, dshFollowupHot, id)
		if err != nil || held {
			return false, err
		}
		var resource domain.Resource
		err = tx.Get("resource", id, &resource)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return false, err
		}
		if err == nil && resource.TaskID != task.ID {
			return false, nil
		}
	}
	return true, nil
}
