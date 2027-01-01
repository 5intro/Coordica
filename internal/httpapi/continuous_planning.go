package httpapi

import (
	"coordica/internal/domain"
	"coordica/internal/jsoninput"
	"encoding/json"
	"io"
	"net/http"
)

// The new authority is a deliberate Owner command; reject omitted, null,
// duplicated or case-aliased version/gate fields rather than inferring zero.
func decodeContinuousPlanning(r *http.Request, in *domain.ContinuousPlanningAuthorizationRequest) error {
	defer r.Body.Close()
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return domain.Fail("invalid_input", "持续规划授权请求读取失败")
	}
	var fields map[string]json.RawMessage
	if err = jsoninput.Decode(raw, &fields, limit); err != nil {
		return domain.Fail("invalid_input", "持续规划授权请求无效")
	}
	required := []string{"expected_version", "enabled", "reason"}
	if err = jsoninput.Required(raw, required...); err != nil {
		return domain.Fail("invalid_input", "必须明确版本、启用或撤销及原因")
	}
	var enabled bool
	if err = json.Unmarshal(fields["enabled"], &enabled); err != nil {
		return domain.Fail("invalid_input", "启用状态必须为布尔值")
	}
	if enabled {
		required = append(required, "expected_work_share_version", "expected_node_id", "expected_goal_version", "expected_goal_authorization_version", "expected_baseline_version", "expected_baseline_digest", "expected_policy_version", "expected_test_policy_version", "requirement_ids", "expected_requirement_revisions", "allowed_paths", "predecessor_task_ids", "expected_predecessor_authorization_versions", "rules")
	}
	if err = jsoninput.Required(raw, required...); err != nil {
		return domain.Fail("invalid_input", "缺少明确的当前授权边界")
	}
	allowed := map[string]bool{}
	for _, field := range required {
		allowed[field] = true
	}
	for field := range fields {
		if !allowed[field] {
			return domain.Fail("invalid_input", "持续规划授权请求含未确认字段")
		}
	}
	if err = jsoninput.Decode(raw, in, limit); err != nil {
		return domain.Fail("invalid_input", "持续规划授权字段无效")
	}
	return nil
}
