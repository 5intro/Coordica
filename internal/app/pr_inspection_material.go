package app

import (
	"context"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

const prMaterialKind = "pr_inspection_material"
const prMaterialMaxFiles = 16

func materialDigest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// PrepareMaterial persists immutable metadata only. The Owner's exact paths
// explicitly bound the read; no other role or future task inherits authority.
func (w *PRInspection) PrepareMaterial(ctx context.Context, a Actor, id string, in domain.PRMaterialRequest) (domain.PRMaterialManifest, error) {
	var empty domain.PRMaterialManifest
	if e := owner(a); e != nil {
		return empty, e
	}
	if len(in.Paths) == 0 || len(in.Paths) > prMaterialMaxFiles || in.ExpectedVersion <= 0 {
		return empty, domain.Fail("invalid_input", "需要 1–16 个明确的完整变更路径及当前卡片版本")
	}
	if _, e := gitops.ParseOID(in.Head); e != nil {
		return empty, domain.Fail("invalid_input", "需要完整固定 Head")
	}
	if _, e := gitops.ParseOID(in.Base); e != nil {
		return empty, domain.Fail("invalid_input", "需要完整固定 Base")
	}
	if _, ok := w.Host.(PRInspectionFileHost); !ok {
		return empty, domain.Fail("source_unavailable", "当前巡检适配器不支持固定文件读取")
	}
	paths := slices.Clone(in.Paths)
	slices.Sort(paths)
	for i, p := range paths {
		if len(p) == 0 || len(p) > 1024 || gitops.ValidatePath(p) != nil || gitops.ScopeSensitivePath(p) || strings.ContainsAny(p, "\r\n\t*?[]") || i > 0 && paths[i-1] == p {
			return empty, domain.Fail("forbidden", "需要明确、非敏感且不重复的仓库相对文件路径")
		}
	}
	var project domain.Project
	var config domain.PRInspectionConfig
	var card domain.PRInspectionCard
	if e := w.Service.DB.View(ctx, func(tx *store.Tx) error {
		var e error
		if project, e = getProject(tx); e != nil {
			return e
		}
		if config, e = readPRInspectionConfig(tx, project); e != nil {
			return e
		}
		if e = tx.Get(prInspectionCardKind, id, &card); e != nil {
			return e
		}
		return nil
	}); e != nil {
		return empty, e
	}
	if card.ProjectID != project.ID || config.RepositoryID <= 0 || card.Summary.RepositoryID != config.RepositoryID {
		return empty, domain.ErrNotFound
	}
	if project.Paused || !config.Enabled || card.Version != in.ExpectedVersion || card.Summary.Head != in.Head || card.Summary.Base != in.Base || card.Summary.HeadRepositoryID != config.RepositoryID || card.Summary.State != "open" || card.EvidenceFailure != "" || card.LatestRound == nil || card.LatestRound.Source != "center" || card.LatestRound.Head != in.Head || card.LatestRound.Base != in.Base {
		return empty, domain.Fail("conflict", "仅可准备当前完整、同仓库、开放 PR 的固定输入")
	}
	observed := slices.Clone(card.LatestRound.ChangedFiles)
	slices.Sort(observed)
	if !slices.Equal(observed, paths) {
		return empty, domain.Fail("conflict", "明确授权的文件必须与全部当前变更文件一致；不会读取遗漏或额外文件")
	}
	scope, e := gitops.NewScope([]string{"**"}, project.ProtectedPaths)
	if e != nil {
		return empty, domain.Fail("forbidden", "项目保护规则无法核实")
	}
	decision := scope.Check(paths)
	if !decision.Allowed || len(decision.Protected) > 0 {
		return empty, domain.Fail("forbidden", "变更文件触及项目保护范围")
	}
	// Each file read has its own exact scope and remote rechecks. The outer
	// deadline bounds the entire finite batch, including slow repositories.
	readCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	out := domain.PRMaterialManifest{PreparedBy: a.ID, ProjectID: project.ID, RepositoryID: config.RepositoryID, PRNumber: card.Summary.Number, CardID: card.ID, CardVersion: card.Version, ProjectVersion: project.Version, PolicyVersion: project.PolicyVersion, ConfigVersion: config.Version, Head: in.Head, Base: in.Base, Complete: true}
	for _, path := range paths {
		entry := domain.PRMaterialEntry{Path: path}
		preview, err := w.FilePreview(readCtx, a, id, path, in.Head, in.Base, in.ExpectedVersion)
		switch {
		case err != nil:
			entry.Failure = "file_preview_unavailable"
		case preview.Status != "added" && preview.Status != "modified":
			// Removed and rename/copy need explicit old-tree material before
			// being safe to prepare. Do not infer an immutable base blob.
			entry.Failure = "change_type_unverified"
		case preview.PreviousPath != "":
			entry.Failure = "previous_path_unverified"
		case preview.DiffState != "complete" || preview.SourceState != "complete":
			entry.Failure = "incomplete_file_evidence"
		case preview.DiffRedacted || preview.SourceRedacted:
			entry.Failure = "sensitive_material_detected"
		default:
			oid := sha1.New()
			fmt.Fprintf(oid, "blob %d\x00", len(preview.Source))
			oid.Write([]byte(preview.Source))
			if hex.EncodeToString(oid.Sum(nil)) != preview.SourceOID {
				entry.Failure = "source_digest_mismatch"
			} else {
				entry.Status = preview.Status
				entry.SourceOID = preview.SourceOID
				entry.SourceSHA256 = materialDigest([]byte(preview.Source))
				entry.SourceBytes = len(preview.Source)
				entry.DiffSHA256 = materialDigest([]byte(preview.Diff))
				entry.DiffBytes = len(preview.Diff)
			}
		}
		if entry.Failure != "" {
			out.Complete = false
		}
		out.Entries = append(out.Entries, entry)
	}
	// Re-read the current remote pair once, after the batch, before any
	// complete record is stored. A stale pair is never retained as current.
	if readCtx.Err() != nil {
		return empty, domain.Fail("source_unavailable", "固定材料准备超时")
	}
	current, round, e := w.Host.ReadInspectedPR(readCtx, project.RepositoryURL, card.Summary)
	if e != nil || current.RepositoryID != config.RepositoryID || current.HeadRepositoryID != config.RepositoryID || current.Number != card.Summary.Number || current.Head != in.Head || current.Base != in.Base || current.State != card.Summary.State || current.Draft != card.Summary.Draft || current.HeadBranch != card.Summary.HeadBranch || current.BaseBranch != card.Summary.BaseBranch || !current.UpdatedAt.Equal(card.Summary.UpdatedAt) || round.Head != in.Head || round.Base != in.Base {
		return empty, domain.Fail("version_conflict", "PR 固定输入需要重新核实，未保存旧材料")
	}
	remotePaths := slices.Clone(round.ChangedFiles)
	slices.Sort(remotePaths)
	if !slices.Equal(remotePaths, paths) {
		return empty, domain.Fail("version_conflict", "PR 变更列表已变化或无法完整核实")
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return empty, e
	}
	out.ID = "pr_material_" + materialDigest(raw)
	e = w.Service.DB.Update(ctx, func(tx *store.Tx) error {
		p, e := getProject(tx)
		if e != nil {
			return e
		}
		cfg, e := readPRInspectionConfig(tx, p)
		if e != nil {
			return e
		}
		var c domain.PRInspectionCard
		if e = tx.Get(prInspectionCardKind, id, &c); e != nil {
			return e
		}
		if p.ID != project.ID || p.Version != project.Version || p.PolicyVersion != project.PolicyVersion || p.Paused || p.RepositoryURL != project.RepositoryURL || !slices.Equal(p.ProtectedPaths, project.ProtectedPaths) || !cfg.Enabled || cfg.Version != config.Version || cfg.RepositoryID != config.RepositoryID || c.Version != card.Version || c.ProjectID != project.ID || c.Summary.Head != in.Head || c.Summary.Base != in.Base || c.EvidenceFailure != "" || c.LatestRound == nil || c.LatestRound.Source != "center" {
			return domain.Fail("version_conflict", "项目或卡片已经变化，未保存旧材料")
		}
		return tx.Put(prMaterialKind, out.ID, out)
	})
	if e != nil {
		return empty, e
	}
	return out, nil
}
