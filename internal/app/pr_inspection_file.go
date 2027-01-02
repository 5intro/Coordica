package app

import (
	"context"
	"coordica/internal/domain"
	githubhost "coordica/internal/github"
	"coordica/internal/gitops"
	"coordica/internal/networkconfig"
	"coordica/internal/store"
	"regexp"
	"slices"
	"strings"
	"time"
)

type PRInspectionFileHost interface {
	ReadInspectedPRFile(context.Context, string, domain.PRInspectionSummary, string, func(string) bool) (domain.PRInspectionFile, error)
}

var prCredentialPattern = regexp.MustCompile(`(?i)\b(?:gh[pousr]_[a-z0-9_]{10,}|github_pat_[a-z0-9_]{10,}|AKIA[A-Z0-9]{16}|xox[baprs]-[a-z0-9-]{10,})\b`)
var prQuotedSecret = regexp.MustCompile(`(?i)["']?(?:token|password|api[_-]?key|access[_-]?key|client[_-]?secret|secret)["']?\s*[:=]\s*["'][^"']+["']`)
var prEncodedSecretLine = regexp.MustCompile(`^[+ -]?\s*[A-Za-z0-9+/]{48,}={0,2}\s*$`)

// Remote source is untrusted UI text, not an Agent prompt, command, or authority.
func redactPRPreview(text string) (string, bool) {
	lines := strings.Split(networkconfig.Redact(text), "\n")
	privateKey := false
	for i, line := range lines {
		if strings.Contains(line, "-----BEGIN ") && strings.Contains(line, "PRIVATE KEY-----") {
			privateKey = true
		}
		if privateKey || prEncodedSecretLine.MatchString(line) {
			lines[i] = "[redacted private material]"
			if strings.Contains(line, "-----END ") && strings.Contains(line, "PRIVATE KEY-----") {
				privateKey = false
			}
			continue
		}
		lines[i] = chatPaths.ReplaceAllString(prCredentialPattern.ReplaceAllString(chatSecrets.ReplaceAllString(prQuotedSecret.ReplaceAllString(line, "[redacted]"), "[redacted]"), "[redacted]"), "[local path redacted]")
	}
	safe := strings.Join(lines, "\n")
	return safe, safe != text
}
func (w *PRInspection) FilePreview(ctx context.Context, a Actor, id, name, head, base string, expectedVersion int64) (domain.PRInspectionFile, error) {
	empty := domain.PRInspectionFile{}
	if e := owner(a); e != nil {
		return empty, e
	}
	if len(name) == 0 || len(name) > 1024 || gitops.ValidatePath(name) != nil || gitops.ScopeSensitivePath(name) || strings.ContainsAny(name, "\r\n\t") {
		return empty, domain.Fail("forbidden", "只允许查看当前项目中非受保护的普通仓库文件")
	}
	if _, e := gitops.ParseOID(head); e != nil {
		return empty, domain.Fail("invalid_input", "需要完整固定 Head")
	}
	if _, e := gitops.ParseOID(base); e != nil {
		return empty, domain.Fail("invalid_input", "需要完整固定 Base")
	}
	h, ok := w.Host.(PRInspectionFileHost)
	if !ok {
		return empty, domain.Fail("source_unavailable", "本机 GitHub 巡检适配器不支持文件预览")
	}
	var cfg domain.PRInspectionConfig
	var project domain.Project
	var card domain.PRInspectionCard
	err := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var e error
		project, e = getProject(tx)
		if e != nil {
			return e
		}
		cfg, e = readPRInspectionConfig(tx, project)
		if e != nil {
			return e
		}
		if !cfg.Enabled || project.Paused {
			return domain.Fail("conflict", "巡检未启用或项目已暂停")
		}
		if e = tx.Get(prInspectionCardKind, id, &card); e != nil {
			return e
		}
		if card.ProjectID != project.ID || cfg.RepositoryID <= 0 || card.Summary.RepositoryID != cfg.RepositoryID {
			return domain.ErrNotFound
		}
		if e = version(card.Version, expectedVersion); e != nil {
			return e
		}
		if card.Summary.Head != head || card.Summary.Base != base || card.EvidenceFailure != "" || card.LatestRound == nil || card.LatestRound.Source != "center" || card.LatestRound.Head != head || card.LatestRound.Base != base {
			return domain.Fail("conflict", "当前提交与固定基线的完整 Center 观察尚未核实，请先重新巡检")
		}
		for _, path := range card.LatestRound.ChangedFiles {
			if path == name {
				return nil
			}
		}
		return domain.Fail("forbidden", "仅可请求当前观察内的变更文件")
	})
	if err != nil {
		return empty, err
	}
	scope, e := gitops.NewScope([]string{"**"}, project.ProtectedPaths)
	if e != nil {
		return empty, domain.Fail("forbidden", "项目保护规则无法核实")
	}
	allowed := func(path string) bool {
		decision := scope.Check([]string{path})
		return gitops.ValidatePath(path) == nil && !gitops.ScopeSensitivePath(path) && decision.Allowed && len(decision.Protected) == 0 && !strings.ContainsAny(path, "\r\n\t")
	}
	if !allowed(name) {
		return empty, domain.Fail("forbidden", "文件触及项目保护范围")
	}
	readCtx, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	out, e := h.ReadInspectedPRFile(readCtx, project.RepositoryURL, card.Summary, name, allowed)
	if e != nil {
		code := githubhost.InspectionErrorCode(e)
		switch code {
		case "file_scope_denied":
			return empty, domain.Fail("forbidden", "变更或原路径触及项目保护范围")
		case "pr_changed_during_read":
			return empty, domain.Fail("version_conflict", "PR Head 或 Base 已变化，请重新巡检")
		default:
			return empty, domain.Fail("source_unavailable", "文件预览不可用："+code)
		}
	}
	if out.Head != head || out.Base != base || out.Path != name || out.PreviousPath != "" && !allowed(out.PreviousPath) {
		return empty, domain.Fail("conflict", "文件预览未匹配当前观察或保护规则")
	}
	// Recheck policy after remote I/O; delayed results cannot disclose under old policy.
	err = w.Service.DB.View(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		c, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		var current domain.PRInspectionCard
		if e = tx.Get(prInspectionCardKind, id, &current); e != nil {
			return e
		}
		if p.ID != project.ID || p.Version != project.Version || p.PolicyVersion != project.PolicyVersion || !slices.Equal(p.ProtectedPaths, project.ProtectedPaths) || p.RepositoryURL != project.RepositoryURL || p.Paused || !c.Enabled || c.Version != cfg.Version || c.RepositoryID != cfg.RepositoryID || current.ProjectID != card.ProjectID || current.Version != card.Version || current.Summary.Head != head || current.Summary.Base != base || current.EvidenceFailure != "" || current.LatestRound == nil || current.LatestRound.Source != "center" || current.LatestRound.Head != head || current.LatestRound.Base != base {
			return domain.Fail("version_conflict", "巡检或项目规则已变化，未返回旧内容")
		}
		return nil
	})
	if err != nil {
		return empty, err
	}
	if out.DiffState == "complete" {
		out.Diff, out.DiffRedacted = redactPRPreview(out.Diff)
	} else {
		out.Diff = ""
	}
	if out.SourceState == "complete" {
		out.Source, out.SourceRedacted = redactPRPreview(out.Source)
	} else {
		out.Source = ""
	}
	if len(out.Diff) > 256<<10 {
		out.Diff = ""
		out.DiffState = "redacted_preview_too_large"
	}
	if len(out.Source) > 256<<10 {
		out.Source = ""
		out.SourceState = "redacted_preview_too_large"
	}
	return out, nil
}
