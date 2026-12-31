package app

import (
	"errors"
	"fmt"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// Confirmed grants remain historical facts. Apply this stricter, consistent
// diagnostic on creation, edits, and new Owner approvals, not old Run receipts.
func taskScopeIssue(paths, baselineRoots, goalRoots, protected []string) *domain.ScopePathIssue {
	issue := func(category string, line int, p, reason string) *domain.ScopePathIssue {
		return &domain.ScopePathIssue{Category: category, Line: line, Path: p,
			Message: fmt.Sprintf("第 %d 行 %q：%s", line, p, reason)}
	}
	if len(paths) == 0 {
		return issue("syntax", 1, "", "请填写至少一个具体相对路径或已授权目录/**。")
	}
	for i, p := range paths {
		base := strings.TrimSuffix(strings.TrimSuffix(p, "/**"), "/")
		if strings.ContainsAny(base, "*?[") {
			return issue("syntax", i+1, p, "不支持文件名或中间目录通配符，请列出具体文件，或选择已授权的专用目录/**。")
		}
		if gitops.ValidatePath(base) != nil || strings.Contains(p, "..") || strings.ContainsAny(base, ":<>\"|\r\n") {
			return issue("syntax", i+1, p, "路径语法无效，请使用仓库内的相对路径和正斜杠。")
		}
		if _, err := gitops.NewScope([]string{p}, nil); err != nil {
			return issue("syntax", i+1, p, "路径语法无效，请使用具体文件或已授权目录/**。")
		}
		for _, roots := range [][]string{baselineRoots, goalRoots} {
			if len(roots) > 0 && literalScope([]string{p}, roots) != nil {
				return issue("outside", i+1, p, "超出已授权目录，请调整范围为项目约定及当前目标允许的目录。")
			}
		}
		if protectedOverlap([]string{p}, protected) {
			return issue("protected", i+1, p, "触及受保护路径，请缩小范围并避开受保护内容。")
		}
	}
	return nil
}
func taskScopeInputs(tx *store.Tx) (baseline, goal, protected []string, err error) {
	p, err := getProject(tx)
	if err != nil {
		return nil, nil, nil, err
	}
	init, err := initialization(tx)
	if err != nil {
		return nil, nil, nil, err
	}
	if init.ApprovedBaseline != nil {
		baseline = init.ApprovedBaseline.AllowedRoots
	}
	var d domain.PlanningDocument
	if err = tx.Get("planning_document", "current", &d); err == nil {
		goal = d.AllowedRoots
	} else if !errors.Is(err, domain.ErrNotFound) {
		return nil, nil, nil, err
	}
	return baseline, goal, p.ProtectedPaths, nil
}
func validateTaskScope(tx *store.Tx, paths []string) error {
	baseline, goal, protected, err := taskScopeInputs(tx)
	if err != nil {
		return err
	}
	if issue := taskScopeIssue(paths, baseline, goal, protected); issue != nil {
		return &domain.ScopePathError{Issue: *issue}
	}
	return nil
}
