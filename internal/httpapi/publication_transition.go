package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"coordica/internal/domain"
	"coordica/internal/jsoninput"
)

func (s *Server) hasPublicationAdapter() bool {
	return s.Integration != nil && s.Integration.PullRequests != nil
}

// The migration is an Owner command carrying an exact reviewed policy.
// Do not permit omitted, null, duplicated or case-aliased authority fields.
func decodePublicationTransition(r *http.Request, dst any, required ...string) error {
	defer r.Body.Close()
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || len(raw) > limit {
		return domain.Fail("invalid_input", "交付迁移请求超过限制")
	}
	bad := domain.Fail("invalid_input", "必须明确当前版本、交付策略及确认字段")
	var fields map[string]json.RawMessage
	if jsoninput.Decode(raw, &fields, limit) != nil || jsoninput.Required(raw, required...) != nil {
		return bad
	}
	if len(fields) != len(required) {
		return bad
	}
	for _, field := range required {
		if _, ok := fields[field]; !ok {
			return bad
		}
	}
	var policy map[string]json.RawMessage
	if jsoninput.Decode(fields["policy"], &policy, limit) != nil || jsoninput.Required(fields["policy"], "mode") != nil {
		return bad
	}
	for field := range policy {
		switch field {
		case "mode", "delivery_mode", "required_checks", "review_providers":
		default:
			return bad
		}
	}
	if providers, ok := policy["review_providers"]; ok {
		var rows []map[string]json.RawMessage
		if json.Unmarshal(providers, &rows) != nil {
			return bad
		}
		for _, row := range rows {
			for field := range row {
				switch field {
				case "provider", "actor_id", "app_id", "kinds", "check_names":
				default:
					return bad
				}
			}
		}
	}
	if jsoninput.Decode(raw, dst, limit) != nil {
		return bad
	}
	return nil
}
