package domain

import (
	"encoding/base64"
	"encoding/json"
	"time"
)

const MaxNodeTestExecutions = 64
const MaxNodeTestExecutionPageBytes = 1 << 20

type TestExecutionCursor struct {
	Time time.Time `json:"time"`
	ID   string    `json:"id"`
}

func EncodeTestExecutionCursor(v TestExecutionCursor) string {
	raw, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func ParseTestExecutionCursor(raw string) (TestExecutionCursor, error) {
	var v TestExecutionCursor
	if raw == "" {
		return v, nil
	}
	if len(raw) > 2048 {
		return v, Fail("invalid_input", "测试历史游标无效")
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(b, &v) != nil || len(v.ID) == 0 || len(v.ID) > 512 || EncodeTestExecutionCursor(v) != raw {
		return TestExecutionCursor{}, Fail("invalid_input", "测试历史游标无效")
	}
	return v, nil
}
