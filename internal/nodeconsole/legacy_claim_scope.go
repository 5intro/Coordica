package nodeconsole

import "coordica/internal/domain"

// Old Center versions included confirmed-but-unclaimed task bodies and did
// not fence historical rows from later transfers. Never expose those in the
// new local workbench, even while operating with its old wire protocol.
func restrictLegacyClaimScope(s *domain.NodeSnapshot) {
	own := map[string]domain.Run{}
	latest := map[string]domain.Run{}
	for _, run := range s.Runs {
		if run.NodeID != s.Node.ID || run.TaskID == "" || run.ID == "" {
			continue
		}
		own[run.ID] = run
		prior, ok := latest[run.TaskID]
		if !ok || run.Generation > prior.Generation || run.Generation == prior.Generation && run.StartedAt.After(prior.StartedAt) {
			latest[run.TaskID] = run
		}
	}
	claimed := map[string]bool{}
	for id := range latest {
		claimed[id] = true
	}
	assigned := map[string]bool{}
	for _, id := range s.AssignedTaskIDs {
		assigned[id] = true
	}
	tasks := make([]domain.Task, 0, len(s.Tasks))
	var assignedIDs, historicalIDs []string
	for _, task := range s.Tasks {
		run, ownsHistory := latest[task.ID]
		if !ownsHistory {
			continue
		}
		sameFence := func(r domain.Run) bool { return domain.TaskClaimFenceMatches(task, r) }
		current, currentOwn := own[task.CurrentRunID]
		assignedOwn := assigned[task.ID] && sameFence(run) &&
			(task.AssignedNodeID == "" || task.AssignedNodeID == s.Node.ID) &&
			(task.DevelopmentNodeID == "" || task.DevelopmentNodeID == s.Node.ID)
		if assignedOwn {
			assignedIDs = append(assignedIDs, task.ID)
		}
		if assignedOwn || currentOwn && sameFence(current) {
			tasks = append(tasks, domain.ScopedClaimedNodeTask(task, run, s.Node.ID, claimed))
		} else {
			tasks = append(tasks, domain.HistoricalNodeTask(run))
			historicalIDs = append(historicalIDs, task.ID)
		}
	}
	s.Tasks, s.AssignedTaskIDs, s.HistoricalTaskIDs = tasks, assignedIDs, historicalIDs
	for i := range s.Requirements {
		if _, claimed := latest[s.Requirements[i].RelatedTaskID]; !claimed {
			s.Requirements[i].RelatedTaskID = ""
		}
	}
}
