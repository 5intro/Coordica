package httpapi

import (
	"context"
	"coordica/internal/domain"
	"encoding/json"
	"net/http"
	"testing"
)

func TestWorkShareOwnerRouteAndVersionBoundary(t *testing.T) {
	f := newBoundaryFixture(t)
	ctx := context.Background()
	a, err := f.server.Service.Authenticate(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.server.Service.CreateProject(ctx, a, "project", domain.Project{Name: "Directed", RepositoryURL: f.server.Service.Dir, TargetBranch: "main", Checks: []domain.Check{{Name: "check", Command: "git", TimeoutSeconds: 1}}}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []http.Handler{f.server.AdminHandler(), f.server.RunnerHandler()} {
		if w := boundaryRequest(h, "POST", "/api/v1/work-shares", f.node.Token, `{"title":"Forged"}`); w.Code == 200 {
			t.Fatal("node created work share")
		}
	}
	w := boundaryRequest(f.server.AdminHandler(), "POST", "/api/v1/work-shares", f.owner, `{"title":"Directed Work"}`)
	var sh domain.WorkShare
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &sh) != nil || sh.ID == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	path := "/api/v1/work-shares/" + sh.ID + "/bind"
	for _, h := range []http.Handler{f.server.AdminHandler(), f.server.RunnerHandler()} {
		if w := boundaryRequest(h, "POST", path, f.node.Token, `{"expected_version":1,"node_id":"","reason":"Forged"}`); w.Code == 200 {
			t.Fatal("node rebound work share")
		}
	}
	w = boundaryRequest(f.server.AdminHandler(), "POST", path, f.owner, `{"expected_version":1,"node_id":"","reason":"Owner confirmation"}`)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = boundaryRequest(f.server.AdminHandler(), "POST", path, f.owner, `{"expected_version":1,"node_id":"","reason":"Stale form"}`)
	if w.Code == 200 {
		t.Fatal("stale binding accepted")
	}
}
