package runner

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
)

// P2 and P2.1 strictly reject the first new field before updating LastSeen.
// Keep the original node visible for diagnosis, never downgrade a claim,
// completion, or existing durable request. Retry the full protocol next poll.
func (r *Runner) legacyPresence(ctx context.Context, capabilities []domain.Capability, failure error) error {
	var remote *apiError
	if !errors.As(failure, &remote) || remote.Status != http.StatusBadRequest ||
		remote.Problem.Code != "invalid_input" || !legacyPresenceField(remote.Problem.Message) {
		return failure
	}
	detail := legacyPresenceDiagnostic(remote.Problem.Message, selfupdate.CurrentBuild())
	legacy := domain.ClaimRequest{Capabilities: make([]domain.Capability, 0, len(capabilities))}
	for _, c := range legacyDSHCapabilities(capabilities) {
		legacy.Capabilities = append(legacy.Capabilities, domain.Capability{Tool: c.Tool, Installed: c.Installed, Version: c.Version, Detail: detail})
	}
	if _, err := r.json(ctx, http.MethodPost, "/api/v1/runner/presence", "", legacy, nil); err != nil {
		return err
	}
	// An acknowledged presence is not permission to claim against an old Center.
	return errors.New(detail)
}

// Exact version mismatch messages only; generic 400s remain failures.
func legacyPresenceField(message string) bool {
	switch message {
	case `无效JSON: json: unknown field "fixed_handoff_version"`,
		`无效JSON: json: unknown field "scope_continuation_version"`,
		`无效JSON: json: unknown field "execution_preflight_version"`,
		`无效JSON: json: unknown field "execution_preflights"`,
		`无效JSON: json: unknown field "executable_source"`,
		`无效JSON: json: unknown field "discovery_code"`,
		`无效JSON: json: unknown field "node_center_merge_version"`:
		return true
	}
	return false
}

// The old peer rejects unknown fields before reporting a release identity.
// Do not infer its version from the first rejected field: some installations
// are custom builds. These release tags were verified against their wire types.
func legacyPresenceDiagnostic(message string, build selfupdate.Build) string {
	type capability struct{ field, label, verifiedRelease string }
	fields := []capability{
		{"fixed_handoff_version", "固定候选跨节点交接协议", "v0.2.6-p3.2"},
		{"scope_continuation_version", "范围补授续作协议", "v0.2.6-p3"},
		{"execution_preflight_version", "原生执行预检协议", "v0.2.6-p3"},
		{"execution_preflights", "执行预检回执", "v0.2.6-p3"},
		{"executable_source", "Harness 发现来源", "v0.2.6-p3"},
		{"discovery_code", "Harness 发现诊断", "v0.2.6-p3"},
		{"node_center_merge_version", "中心合并责任协议", "v0.2.6-p3"},
	}
	runner := build.Tag
	if runner == "" {
		runner = "源码构建（发布版本未知）"
		if build.Clean && len(build.Commit) == 40 {
			runner += " " + build.Commit[:12]
		}
	}
	for _, c := range fields {
		if message == fmt.Sprintf("无效JSON: json: unknown field %q", c.field) {
			return fmt.Sprintf("仅在线（不允许领取）：Center 拒绝 %s（%s）；Runner %s。Center 实际版本未核实；已核实 %s 支持此字段（其他字段仍须完整握手）。请先更新 Center，再更新 Runner 至兼容版本，保留原身份与配对，无需重新配对。", c.label, c.field, runner, c.verifiedRelease)
		}
	}
	return "仅在线（不允许领取）：Center 拒绝完整能力握手。请先更新 Center，再更新 Runner；无需重新配对。"
}
