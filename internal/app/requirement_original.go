package app

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"coordica/internal/domain"
	"coordica/internal/store"
)

// RequirementOriginals keeps file evidence separate from the editable contract
// sent to planning, execution and existing requirement readers.
type RequirementOriginals struct {
	Service *Service
}

func (o RequirementOriginals) Import(ctx context.Context, a Actor, key string, in domain.RequirementImport) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	raw, err := in.DecodeOriginal()
	if err != nil {
		return nil, err
	}
	check := func(tx *store.Tx) error {
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		if project.ID != in.ProjectID {
			return domain.Fail("version_conflict", "项目已变化，请重新选择规划书")
		}
		return nil
	}
	return o.Service.mutateWithCheck(ctx, a, key, "requirement.import", in, check, func(tx *store.Tx) (any, error) {
		// Import is intake only. Even with an admitted goal, do not enqueue
		// planning or grant the file any execution or initialization authority.
		r, err := recordRequirement(o.Service, tx, a, domain.Requirement{Title: in.Title, Body: in.Body})
		if err != nil {
			return nil, err
		}
		return r, tx.InsertRequirementOriginal(in.ProjectID, r.ID, in.Filename, raw)
	})
}

func (o RequirementOriginals) Read(ctx context.Context, a Actor, id string) (domain.RequirementOriginalDownload, error) {
	var out domain.RequirementOriginalDownload
	if err := owner(a); err != nil {
		return out, err
	}
	if !domain.ChatIdentifier.MatchString(id) {
		return out, domain.ErrNotFound
	}
	err := o.Service.DB.View(ctx, func(tx *store.Tx) error {
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		var r domain.Requirement
		if err := tx.Get("requirement", id, &r); err != nil {
			return err
		}
		meta, raw, err := tx.RequirementOriginal(project.ID, r.ID)
		if err != nil {
			return err
		}
		out = domain.RequirementOriginalDownload{
			RequirementID: r.ID, Original: meta, ContentBase64: base64.StdEncoding.EncodeToString(raw),
		}
		return nil
	})
	return out, err
}
