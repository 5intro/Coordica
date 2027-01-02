package relay

import (
	"net/http/httptest"
	"testing"
)

func TestPRInspectionAllowedOnlyExactNodeRoutes(t *testing.T) {
	for _, v := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/api/v1/runner/pr-inspection", true},
		{"GET", "/api/v1/runner/pr-inspection/status", true},
		{"POST", "/api/v1/runner/pr-inspection/receipt", true},
		{"GET", "/api/v1/runner/pr-inspection/receipt", false},
		{"POST", "/api/v1/runner/pr-inspection/status", false},
		{"GET", "/api/v1/runner/pr-inspection?node_id=other", false},
		{"GET", "/api/v1/pr-inspection", false},
		{"POST", "/api/v1/pr-inspection/bind", false},
	} {
		if got := allowed(httptest.NewRequest(v.method, v.path, nil)); got != v.want {
			t.Errorf("%s %s: %t", v.method, v.path, got)
		}
	}
}
