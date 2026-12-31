package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func acceptedSharedDocument(tx *store.Tx, grant domain.DocumentShare) (domain.SharedRunnerDocument, bool, error) {
	if grant.DocumentID == "baseline" {
		current, err := initialization(tx)
		if err != nil {
			return domain.SharedRunnerDocument{}, false, err
		}
		if current.ApprovedVersion != grant.DocumentVersion || current.ApprovedDigest != grant.Digest || baselineGate(tx, nil, false) != nil {
			return domain.SharedRunnerDocument{}, false, nil
		}
		b := current.ApprovedBaseline
		// Share normative text only; no original feedback, analysis, or command arguments.
		body := strings.Join([]string{"需求\n" + b.Requirements, "验收\n" + b.Acceptance, "架构\n" + b.Architecture, "目录与模块责任\n" + b.Modules,
			"代码与接口约定\n" + b.Conventions, "测试约定\n" + b.Testing, "功能与未完成项\n" + b.Functionality, "风险\n" + b.Risks,
			"允许目录\n" + strings.Join(b.AllowedRoots, "、"), "受保护路径\n" + strings.Join(b.ProtectedPaths, "、")}, "\n\n")
		return domain.SharedRunnerDocument{ID: "baseline", NodeID: grant.NodeID, Version: grant.DocumentVersion, Digest: grant.Digest, Title: "已确认项目约定", Body: body}, true, nil
	}
	var doc domain.DocumentProposal
	err := tx.Get("document_proposal", grant.DocumentID, &doc)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.SharedRunnerDocument{}, false, nil
	}
	if err != nil {
		return domain.SharedRunnerDocument{}, false, err
	}
	if doc.ProjectID != grant.ProjectID || doc.State != "accepted" || doc.Decision == nil ||
		doc.Decision.Action != "accept" || doc.Decision.DocumentVersion != grant.DocumentVersion ||
		doc.Digest != grant.Digest || proposalDigest(doc) != doc.Digest {
		return domain.SharedRunnerDocument{}, false, nil
	}
	// Only the specific accepted supplement is shared. Its source, private run,
	// original requirement, and review notes are not included in the response.
	return domain.SharedRunnerDocument{ID: doc.ID, NodeID: grant.NodeID, Version: grant.DocumentVersion, Digest: doc.Digest, Title: doc.Title, Body: doc.Body}, true, nil
}

func (d DocumentReviews) Share(ctx context.Context, a Actor, key string, in domain.DocumentShareRequest) (json.RawMessage, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	if !domain.ChatIdentifier.MatchString(in.NodeID) || !domain.ChatIdentifier.MatchString(in.DocumentID) ||
		in.DocumentVersion <= 0 || in.ExpectedVersion < 0 || (in.Action != "grant" && in.Action != "revoke") {
		return nil, domain.Fail("invalid_input", "需要明确的文档版本与节点")
	}
	return d.Service.mutate(ctx, a, key, "document.share", in, func(tx *store.Tx) (any, error) {
		p, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		if p.ID != in.ProjectID {
			return nil, domain.Fail("forbidden", "项目不匹配")
		}
		id := Hash(in.ProjectID + "\x00" + in.DocumentID + "\x00" + in.NodeID)
		var old domain.DocumentShare
		err = tx.Get("document_share", id, &old)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
		if old.Version != in.ExpectedVersion {
			return nil, domain.Fail("conflict", "共享记录已变更，请刷新")
		}
		grant := domain.DocumentShare{ID: id, ProjectID: p.ID, DocumentID: in.DocumentID, DocumentVersion: in.DocumentVersion,
			Digest: in.Digest, NodeID: in.NodeID, Version: old.Version + 1, Revoked: in.Action == "revoke"}
		if grant.Revoked {
			if old.Version == 0 || old.Revoked || old.DocumentVersion != in.DocumentVersion || old.Digest != in.Digest {
				return nil, domain.Fail("conflict", "未找到该版本的有效共享")
			}
		} else {
			var node domain.Node
			if err := tx.Get("node", in.NodeID, &node); err != nil || node.Revoked {
				return nil, domain.Fail("forbidden", "节点未配对或已撤销")
			}
			if _, ok, err := acceptedSharedDocument(tx, grant); err != nil {
				return nil, err
			} else if !ok {
				return nil, domain.Fail("conflict", "文档尚未确认或版本已改变")
			}
		}
		if err := tx.Put("document_share", id, grant); err != nil {
			return nil, err
		}
		return grant, d.Service.audit(tx, a, "document.share."+in.Action, id, "")
	})
}

func runnerSharedDocuments(tx *store.Tx, projectID, nodeID string) ([]domain.SharedRunnerDocument, error) {
	out := []domain.SharedRunnerDocument{}
	shares, err := store.List[domain.DocumentShare](tx, "document_share")
	if err != nil {
		return nil, err
	}
	for _, share := range shares {
		if share.Revoked || share.ProjectID != projectID || share.NodeID != nodeID {
			continue
		}
		doc, ok, err := acceptedSharedDocument(tx, share)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, doc)
		}
	}
	return out, nil
}
