package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicationTransitionTransportRejectsAmbiguousAuthority(t *testing.T) {
	type policy struct {
		Mode string `json:"mode"`
	}
	type command struct {
		ExpectedVersion int    `json:"expected_version"`
		Policy          policy `json:"policy"`
	}
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`{"expected_version":1,"policy":{"mode":"direct"}}`, true},
		{`{"policy":{"mode":"direct"}}`, false},
		{`{"expected_version":null,"policy":{"mode":"direct"}}`, false},
		{`{"expected_version":1,"expected_version":2,"policy":{"mode":"direct"}}`, false},
		{`{"expected_version":1,"Expected_Version":2,"policy":{"mode":"direct"}}`, false},
		{`{"expected_version":1,"policy":{"mode":"direct","Mode":"github"}}`, false},
		{`{"expected_version":1,"policy":{"mode":"direct","token":"secret"}}`, false},
		{`{"expected_version":1,"policy":{}}`, false},
		{`{"expected_version":1,"policy":null}`, false},
		{`{"expected_version":1,"policy":{"mode":"direct"}} {}`, false},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.raw))
		var cmd command
		err := decodePublicationTransition(r, &cmd, "expected_version", "policy")
		if (err == nil) != tc.valid {
			t.Fatalf("case valid=%v, got %v", tc.valid, err)
		}
	}
}

func TestPublicationMigrationRoutesStayOwnerOnly(t *testing.T) {
	f := newBoundaryFixture(t)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/tasks/task_example/publication-preview"},
		{"GET", "/api/v1/candidates/cand_example/publication-preview"},
		{"POST", "/api/v1/project/publication/preview"},
		{"POST", "/api/v1/project/publication/confirm"},
		{"POST", "/api/v1/candidates/cand_example/delivery-migration/preview"},
		{"POST", "/api/v1/candidates/cand_example/delivery-migration"},
	} {
		if w := boundaryRequest(f.server.AdminHandler(), tc.method, tc.path, f.node.Token, "{}"); w.Code != 403 {
			t.Fatalf("node reached owner publication API %s %d", tc.path, w.Code)
		}
		if w := boundaryRequest(f.server.RunnerHandler(), tc.method, tc.path, f.owner, "{}"); w.Code != 403 && w.Code != 404 {
			t.Fatalf("runner listener exposed owner publication API %s %d", tc.path, w.Code)
		}
	}
}
