package app

import (
	"errors"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func validateCodexPilotTask(enabled bool, task domain.Task) error {
	if task.CodexPilotNodeID == "" {
		return nil
	}
	if !enabled {
		return domain.Fail("forbidden", "当前中心未启用 Codex 内测节点选择")
	}
	if task.Tool != "codex" || task.MaxRepairs != 0 || task.MaxRetries != 0 {
		return domain.Fail("invalid_input", "固定节点内测仅支持 Codex 且只能领取一次实现任务；max_repairs（修复轮数）及 max_retries（重试次数）只允许 0")
	}
	return nil
}

func validateCodexPilotNode(tx *store.Tx, nodeID string) error {
	var node domain.Node
	if err := tx.Get("node", nodeID, &node); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Fail("invalid_input", "所选 Runner 未配对")
		}
		return err
	}
	settings, err := automation(tx)
	if err != nil {
		return err
	}
	_, _, compatible := taskExecution(node, "codex", settings)
	if !nodeAllows(node, "codex", "implement") || !available(node.Capabilities, "codex") || !compatible {
		return domain.Fail("invalid_input", "所选 Runner 未报告兼容且已启用的 Codex")
	}
	return nil
}

// A bound implementation gets one Run. Candidate reviews retain the existing
// independent reviewer selection after implementation has completed.
func codexPilotClaimEligible(enabled bool, task domain.Task, nodeID string) bool {
	if task.CodexPilotNodeID == "" {
		return true
	}
	if !enabled {
		return false
	}
	return task.State != "ready" || task.Generation == 0 && task.Tool == "codex" && task.CodexPilotNodeID == nodeID
}
