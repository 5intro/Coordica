package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"coordica/internal/app"
	"coordica/internal/domain"
)

func TestAgreementRevisionHTTPBoundariesAndHistory(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	svc := f.server.Service
	seedHTTPBaseline(t, svc)
	owner := app.Actor{ID: "owner", Role: "owner"}
	ctx := t.Context()
	p, err := svc.Project(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.ProjectAction(ctx, owner, "pause-agreement", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); err != nil {
		t.Fatal(err)
	}
	initial, err := svc.Initialization(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	req := domain.AgreementRevisionRequest{ExpectedVersion: initial.Version, Digest: initial.Digest, Baseline: *initial.ApprovedBaseline, Reason: "Fixture change"}
	req.Baseline.Conventions = "New conventions"
	raw, _ := json.Marshal(req)
	h := f.server.AdminHandler()
	for _, token := range []string{f.node.Token, b.chat.Token} {
		for _, route := range []struct{ method, path, body string }{{"POST", "/api/v1/initialization/revise-agreement", string(raw)}, {"GET", "/api/v1/initialization/agreement-history", ""}} {
			w := boundaryRequest(h, route.method, route.path, token, route.body)
			if w.Code != http.StatusForbidden {
				t.Fatalf("non-owner %s: %d %s", route.path, w.Code, w.Body.String())
			}
		}
	}
	w := boundaryRequest(h, "POST", "/api/v1/initialization/revise-agreement", f.owner, string(raw))
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	w = boundaryRequest(h, "GET", "/api/v1/initialization/agreement-history", f.owner, "")
	var history []domain.Initialization
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &history) != nil || len(history) != 2 || history[0].ApprovedBaseline.Conventions != "New conventions" || history[1].Digest != initial.Digest {
		t.Fatal(w.Code, w.Body.String())
	}
}
