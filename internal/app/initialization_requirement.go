package app

import (
	"encoding/json"
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

var errInitializationRequirement = domain.Fail("version_conflict", "访谈来源需求已修订、撤回或无法核对；请回需求池重新选择。")

func selectInitializationRequirement(tx *store.Tx, a Actor, reference *domain.WorkReference) (*domain.InitializationRequirementSource, error) {
	if reference == nil {
		return nil, nil
	}
	reader, err := newWorkReader(tx, a)
	if err != nil {
		return nil, err
	}
	fact, err := reader.fact(*reference)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, errInitializationRequirement
	}
	if err != nil {
		return nil, err
	}
	if fact.Reference != *reference {
		return nil, errInitializationRequirement
	}
	source, err := activeInitializationRequirement(tx, reference.ID, reference.Revision)
	if err != nil {
		return nil, err
	}
	return &domain.InitializationRequirementSource{
		ID: reference.ID, ContentRevision: reference.Revision,
		ContentDigest: initializationRequirementDigest(source),
		ScopeDigest:   initializationSourceScope(reader.project.ID, reader.epoch),
	}, nil
}

func activeInitializationRequirement(tx *store.Tx, id string, revision int64) (*domain.RequirementContext, error) {
	var current domain.Requirement
	if err := tx.Get("requirement", id, &current); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, errInitializationRequirement
		}
		return nil, err
	}
	if current.ID != id || !domain.RequirementActive(current) || domain.RequirementRevisionNumber(current) != revision {
		return nil, errInitializationRequirement
	}
	source, err := savedInitializationRequirement(tx, id, revision)
	if err != nil {
		return nil, err
	}
	if source.Title != current.Title || source.Body != current.Body ||
		(revision == 1 && current.OriginalText != "" && current.OriginalText != current.Body) {
		return nil, errInitializationRequirement
	}
	return source, nil
}

func savedInitializationRequirement(tx *store.Tx, id string, revision int64) (*domain.RequirementContext, error) {
	var saved domain.RequirementRevision
	if err := tx.Get("requirement_revision", requirementRevisionID(id, revision), &saved); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, errInitializationRequirement
		}
		return nil, err
	}
	r := saved.Requirement
	if r.ID != id || domain.RequirementRevisionNumber(r) != revision || !domain.RequirementActive(r) ||
		(revision == 1 && r.OriginalText != "" && r.OriginalText != r.Body) {
		return nil, errInitializationRequirement
	}
	if err := domain.ValidateRequirementProposal(domain.RequirementProposal{Title: r.Title, Body: r.Body}); err != nil {
		return nil, errInitializationRequirement
	}
	return &domain.RequirementContext{ID: id, ContentRevision: revision, State: "active", Title: r.Title, Body: r.Body}, nil
}

func initializationRequirementDigest(source *domain.RequirementContext) string {
	encoded, _ := json.Marshal(source)
	return Hash(string(encoded))
}

func initializationSourceScope(projectID, epoch string) string {
	return Hash("initialization.requirement\x00" + projectID + "\x00" + epoch)
}

func boundInitializationRequirement(tx *store.Tx, binding *domain.InitializationRequirementSource) (*domain.RequirementContext, error) {
	if binding == nil {
		return nil, nil
	}
	project, err := getProject(tx)
	if err != nil {
		return nil, err
	}
	epoch, err := store.CoordinationEpoch(tx)
	if err != nil {
		return nil, err
	}
	if initializationSourceScope(project.ID, epoch) != binding.ScopeDigest {
		return nil, errInitializationRequirement
	}
	source, err := activeInitializationRequirement(tx, binding.ID, binding.ContentRevision)
	if err != nil {
		return nil, err
	}
	if initializationRequirementDigest(source) != binding.ContentDigest {
		return nil, errInitializationRequirement
	}
	return source, nil
}

// Historical evidence can be checked after restore without reinstating the
// storage scope that was needed to operate the draft.
func initializationSourceVerified(tx *store.Tx, v domain.Initialization) bool {
	if v.Status != "initialized" {
		_, err := boundInitializationRequirement(tx, v.SourceRequirement)
		return err == nil
	}
	binding := v.SourceRequirement
	source, err := savedInitializationRequirement(tx, binding.ID, binding.ContentRevision)
	return err == nil && initializationRequirementDigest(source) == binding.ContentDigest
}

func requireInitialInterview(tx *store.Tx, current domain.Initialization) error {
	tasks, err := store.List[domain.Task](tx, "task")
	if err != nil {
		return err
	}
	history, err := store.List[domain.Initialization](tx, "initialization_baseline")
	if err != nil {
		return err
	}
	if current.ApprovedVersion != 0 || len(tasks) != 0 || len(history) != 0 {
		return domain.Fail("conflict", "带需求来源的访谈仅用于尚未确认约定、没有任务的新项目")
	}
	return nil
}

func ownerForBoundInitialization(tx *store.Tx, a Actor) error {
	var current domain.Initialization
	err := tx.Get("initialization", "current", &current)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.SourceRequirement != nil {
		return owner(a)
	}
	return nil
}

func checkBoundInitializationAnswer(tx *store.Tx, a Actor, current domain.Initialization, answer domain.InitializationAnswer) error {
	if err := owner(a); err != nil {
		return err
	}
	if _, err := boundInitializationRequirement(tx, current.SourceRequirement); err != nil {
		return err
	}
	// Allow a retry of the last answer against its original source. An
	// explicitly selected replacement starts with empty feedback.
	if current.Version == answer.ExpectedVersion+1 && len(current.Feedback) > 0 {
		last := current.Feedback[len(current.Feedback)-1]
		if last.Version == answer.ExpectedVersion && last.Source == answer.Source {
			return nil
		}
	}
	return version(current.Version, answer.ExpectedVersion)
}

func discardInitializationResult(v *domain.Initialization) {
	v.Status, v.Detail = "draft", errInitializationRequirement.Error()
	v.Result, v.Digest = nil, ""
}
