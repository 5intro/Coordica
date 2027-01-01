package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"coordica/internal/domain"
	"coordica/internal/jsoninput"
)

// Optional mutation fields must be omitted, not null. Reject duplicate and
// differently cased aliases before decoding so a zero cannot silently replace
// an intended existing value. The deprecated project/budget route stays intact.
func decodeTaskBudget(r *http.Request, in *domain.BudgetRequest) error {
	defer r.Body.Close()
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return domain.Fail("invalid_input", "预算请求读取失败")
	}
	var fields map[string]json.RawMessage
	if err = jsoninput.Decode(body, &fields, limit); err != nil {
		return domain.Fail("invalid_input", "预算请求无效: "+err.Error())
	}
	if err = jsoninput.Required(body, "expected_version", "reason"); err != nil {
		return domain.Fail("invalid_input", "预算请求需要任务版本和明确理由")
	}
	for key := range fields {
		switch key {
		case "expected_version", "reason", "budget_seconds", "max_repairs", "max_retries", "clear_time_limit":
		default:
			return domain.Fail("invalid_input", "未知预算请求字段")
		}
	}
	if err = json.Unmarshal(body, in); err != nil {
		return domain.Fail("invalid_input", "预算请求字段无效")
	}
	return nil
}
