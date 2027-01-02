package httpapi

import (
	"net/http"

	"coordica/internal/app"
	"coordica/internal/domain"
)

// P2 drops unknown fields and validates task membership using local Runs
// alone. Negotiate only the shape of an already authorized snapshot.
func (s *Server) runnerState(w http.ResponseWriter, r *http.Request, actor app.Actor) (domain.NodeSnapshot, error) {
	w.Header().Add("Vary", "X-Coordica-Assigned-Tasks")
	w.Header().Add("Vary", "X-Coordica-Dispatch-Diagnostics")
	snapshot, err := s.Service.NodeSnapshot(r.Context(), actor)
	if r.Header.Get("X-Coordica-Dispatch-Diagnostics") != "1" {
		snapshot.DispatchDiagnostics = nil
	}
	if err != nil || len(snapshot.AssignedTaskIDs) == 0 || r.Header.Get("X-Coordica-Assigned-Tasks") == "1" {
		return snapshot, err
	}
	seen := make(map[string]bool, len(snapshot.Runs))
	for _, run := range snapshot.Runs {
		seen[run.TaskID] = true
	}
	tasks := make([]domain.Task, 0, len(snapshot.Tasks))
	for _, task := range snapshot.Tasks {
		if seen[task.ID] {
			tasks = append(tasks, task)
		}
	}
	snapshot.Tasks = tasks
	snapshot.AssignedTaskIDs = nil
	return snapshot, nil
}
