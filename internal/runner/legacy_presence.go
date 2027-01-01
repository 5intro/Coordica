package runner

import (
	"context"
	"errors"
	"net/http"

	"coordica/internal/domain"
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
	const detail = "中心版本不支持执行预检与范围续作，仅上报在线状态。请先升级中心，保留原配对。"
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
