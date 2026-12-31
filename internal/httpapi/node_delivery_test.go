package httpapi

import (
	"net/http"
	"testing"
)

func TestNodeDeliveryRoutesAreNodeOnly(t *testing.T) {
	f := newBoundaryFixture(t)
	routes := []string{"next", "authorize", "receipt", "input"}
	for _, r := range routes {
		path := "/api/v1/runner/node-delivery/" + r
		if !runnerRoute(testRequest(http.MethodPost, path)) {
			t.Fatal("not recognized", path)
		}
		if runnerRoute(testRequest(http.MethodGet, path)) {
			t.Fatal("GET unexpectedly recognized", path)
		}
		for _, h := range []http.Handler{f.server.AdminHandler(), f.server.RunnerHandler()} {
			if w := boundaryRequest(h, "POST", path, f.owner, `{}`); w.Code == 200 {
				t.Fatal("Owner credential used as node", path)
			}
		}
		if r != "next" {
			if w := boundaryRequest(f.server.RunnerHandler(), "POST", path, f.node.Token, `{}`); w.Code == 200 {
				t.Fatal("missing grant accepted", path)
			}
		}
	}
}
func testRequest(method, path string) *http.Request {
	r, _ := http.NewRequest(method, path, nil)
	return r
}
