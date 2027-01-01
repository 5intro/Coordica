package nodeconsole

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/jsoninput"
)

func (s *Server) nodeTests(w http.ResponseWriter, r *http.Request) {
	if s.ExpectedNodeID == "" {
		problem(w, http.StatusForbidden, "forbidden", "请先完成本机节点配对")
		return
	}
	if r.URL.RawQuery != "" || r.ContentLength != 0 {
		problem(w, http.StatusBadRequest, "invalid_input", "本机测试列表不接受参数")
		return
	}
	var result domain.NodeTestsSnapshot
	if !s.call(w, r, http.MethodGet, "/api/v1/runner/tests", "", nil, &result) {
		return
	}
	if result.Permission.NodeID != s.ExpectedNodeID || result.Permission.Version < 0 ||
		!result.Permission.Enabled && (len(result.Tests) > 0 || len(result.Checks) > 0 || len(result.Executions) > 0) {
		problem(w, http.StatusBadGateway, "invalid_center_response", "中心返回了不属于本机的测试权限或记录")
		return
	}
	seen := map[string]bool{}
	for _, test := range result.Tests {
		if test.NodeID != s.ExpectedNodeID || test.ID == "" || test.TaskID == "" || test.Version < 1 || seen[test.ID] || !validNodeTestEvidence(test) {
			problem(w, http.StatusBadGateway, "invalid_center_response", "中心返回了不属于本机的测试记录")
			return
		}
		seen[test.ID] = true
	}
	for _, check := range result.Checks {
		if check.RunID == "" || check.TaskID == "" || check.CheckName == "" || !validTestEvidenceFields(check.State, check.Source, check.Commit, check.DeliveryID) {
			problem(w, http.StatusBadGateway, "invalid_center_response", "中心返回了不一致的检查回执")
			return
		}
	}
	seenExecutions := map[string]bool{}
	for _, execution := range result.Executions {
		if execution.ID == "" || seenExecutions[execution.ID] || execution.NodeID != s.ExpectedNodeID || execution.TaskID == "" || execution.RunID == "" || execution.Detail != "" || len(execution.Checks) == 0 {
			problem(w, http.StatusBadGateway, "invalid_center_response", "中心返回了不属于本机的执行记录")
			return
		}
		for _, check := range execution.Checks {
			if check.Output != "" {
				problem(w, http.StatusBadGateway, "invalid_center_response", "本机测试回执包含不允许的原始输出")
				return
			}
		}
		seenExecutions[execution.ID] = true
	}
	respond(w, http.StatusOK, result)
}

func (s *Server) saveNodeTest(w http.ResponseWriter, r *http.Request) {
	if s.ExpectedNodeID == "" {
		problem(w, http.StatusForbidden, "forbidden", "请先完成本机节点配对")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "invalid_input", "本机测试保存需要 JSON")
		return
	}
	if r.Header.Get("Origin") == "" && r.Header.Get("X-Coordica-Local") != "1" {
		problem(w, http.StatusForbidden, "forbidden", "请从本机页面保存测试")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if strings.TrimSpace(key) == "" || len(key) > 200 || r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "invalid_input", "测试保存需要幂等键，且不接受 URL 参数")
		return
	}
	defer r.Body.Close()
	const max = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	var input domain.NodeTestSave
	var fields map[string]json.RawMessage
	if err != nil || jsoninput.Decode(raw, &input, max) != nil || jsoninput.Required(raw, "expected_version", "permission_version", "test") != nil ||
		json.Unmarshal(raw, &fields) != nil || jsoninput.Required(fields["test"], "id", "task_id", "name", "description", "procedure", "expected_result", "enabled") != nil {
		problem(w, http.StatusBadRequest, "invalid_input", "测试保存需要完整、无歧义的 JSON 字段")
		return
	}
	var result domain.NodeTest
	if !s.call(w, r, http.MethodPost, "/api/v1/runner/tests", key, input, &result) {
		return
	}
	v := input.Test
	if result.NodeID != s.ExpectedNodeID || result.ID != v.ID || result.TaskID != v.TaskID || result.Version != input.ExpectedVersion+1 ||
		result.Name != v.Name || result.Description != v.Description || result.Procedure != v.Procedure || result.ExpectedResult != v.ExpectedResult ||
		result.Enabled != v.Enabled || result.RunID != v.RunID || result.CheckName != v.CheckName || result.DeliveryID != v.DeliveryID || !validNodeTestEvidence(result) {
		problem(w, http.StatusBadGateway, "invalid_center_response", "未收到与本机保存内容一致的测试回执")
		return
	}
	respond(w, http.StatusOK, result)
}

func validTestEvidenceFields(state, source, commit, deliveryID string) bool {
	if state != "passed" && state != "failed" {
		return false
	}
	if source != "run" && source != "node_delivery" || (source == "node_delivery") != (deliveryID != "") {
		return false
	}
	_, err := gitops.ParseOID(commit)
	return err == nil
}
func validNodeTestEvidence(test domain.NodeTest) bool {
	if test.RunID == "" {
		return test.CheckName == "" && test.DeliveryID == "" && test.Evidence == nil
	}
	e := test.Evidence
	return e != nil && e.RunID == test.RunID && e.CheckName == test.CheckName && test.CheckName != "" &&
		validTestEvidenceFields(e.State, e.Source, e.Commit, test.DeliveryID)
}
