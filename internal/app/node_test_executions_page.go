package app

import (
	"context"
	"encoding/json"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func (s *Service) NodeTestExecutions(ctx context.Context, a Actor, after string) (domain.NodeTestExecutionsPage, error) {
	out := domain.NodeTestExecutionsPage{Executions: []domain.TestExecution{}}
	cursor, err := domain.ParseTestExecutionCursor(after)
	if err != nil {
		return out, err
	}
	err = s.DB.View(ctx, func(tx *store.Tx) error {
		if _, err := nodeConsoleActor(tx, a); err != nil {
			return err
		}
		project, err := getProject(tx)
		if err != nil {
			return err
		}
		out.Permission, err = nodeTestPermission(tx, project.ID, a.NodeID)
		if err != nil || !out.Permission.Enabled {
			return err
		}
		records, err := ownTestExecutions(tx, project.ID, a.NodeID)
		if err != nil {
			return err
		}
		return fillNodeExecutionPage(&out, records, cursor)
	})
	return out, err
}

// Keyset pagination uses the same descending time / ascending ID ordering as
// executionRecords. Newer receipts do not shift a historic page boundary.
func fillNodeExecutionPage(out *domain.NodeTestExecutionsPage, records []domain.TestExecution, cursor domain.TestExecutionCursor) error {
	size := 0
	for _, record := range records {
		at := executionTime(record)
		if cursor.ID != "" && (at.After(cursor.Time) || (at.Equal(cursor.Time) && record.ID <= cursor.ID)) {
			continue
		}
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		// Leave room for the response envelope, separator and cursor.
		if len(raw) > domain.MaxNodeTestExecutionPageBytes-4096 {
			return domain.Fail("context_limit", "单条历史检查记录超过传输上限，请在中心查看")
		}
		if len(out.Executions) >= domain.MaxNodeTestExecutions || size+len(raw)+1 > domain.MaxNodeTestExecutionPageBytes-4096 {
			last := out.Executions[len(out.Executions)-1]
			out.NextCursor = domain.EncodeTestExecutionCursor(domain.TestExecutionCursor{Time: executionTime(last), ID: last.ID})
			break
		}
		out.Executions = append(out.Executions, record)
		size += len(raw) + 1
	}
	return nil
}
