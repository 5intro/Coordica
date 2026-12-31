package relay

import (
	"net/http"
	"testing"
)

func TestNodeDeliveryRelayExactRoutes(t *testing.T) {
	for _, action := range []string{"next", "authorize", "receipt", "input"} {
		path := "https://center.invalid/api/v1/runner/node-delivery/" + action
		for _, m := range []string{"POST", "GET", "DELETE"} {
			r, _ := http.NewRequest(m, path, nil)
			if allowed(r) != (m == "POST") {
				t.Fatal(m, path)
			}
		}
	}
	r, _ := http.NewRequest("POST", "https://center.invalid/api/v1/runner/node-delivery/other", nil)
	if allowed(r) {
		t.Fatal("unknown delivery endpoint admitted")
	}
}
