package httpapi

import (
	"context"
	"coordica/internal/domain"
	"encoding/json"
	"net/http"
	"testing"
)

func TestContinuousPlanningOwnerRoutesAndStrictAuthorization(t *testing.T) {
	f := newBoundaryFixture(t)
	ctx := context.Background()
	owner, err := f.server.Service.Authenticate(ctx, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.server.Service.CreateProject(ctx, owner, "project", domain.Project{Name: "Synthetic", RepositoryURL: f.server.Service.Dir, TargetBranch: "main", Checks: []domain.Check{{Name: "check", Command: "git", TimeoutSeconds: 1}}}); err != nil {
		t.Fatal(err)
	}
	w := boundaryRequest(f.server.AdminHandler(), "POST", "/api/v1/work-shares", f.owner, `{"title":"Synthetic Share"}`)
	var share domain.WorkShare
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &share) != nil || share.ID == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	path := "/api/v1/continuous-planning/" + share.ID
	for _, handler := range []http.Handler{f.server.AdminHandler(), f.server.RunnerHandler()} {
		for _, methodPath := range [][2]string{{"GET", "/api/v1/continuous-planning"}, {"GET", path + "/history"}, {"POST", path}} {
			if w := boundaryRequest(handler, methodPath[0], methodPath[1], f.node.Token, `{"expected_version":0,"enabled":false,"reason":"Forged"}`); w.Code == 200 {
				t.Fatal("Runner acquired Owner planning rule access", methodPath)
			}
		}
	}
	w = boundaryRequest(f.server.AdminHandler(), "GET", "/api/v1/continuous-planning", f.owner, "")
	var status []domain.ContinuousPlanningAuthorizationStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || len(status) != 1 || status[0].Authorization.WorkShareID != share.ID || status[0].Authorization.Version != 0 || status[0].Authorization.Enabled {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, body := range []string{
		`{"enabled":false,"reason":"no observed version"}`,
		`{"expected_version":0,"enabled":null,"reason":"ambiguous"}`,
		`{"expected_version":0,"enabled":false,"enabled":true,"reason":"ambiguous"}`,
		`{"expected_version":0,"enabled":false,"Enabled":true,"reason":"ambiguous alias"}`,
		`{"expected_version":0,"enabled":true,"reason":"missing observed fences"}`,
		`{"expected_version":0,"enabled":false,"reason":"not reauthorize","rules":"unexpected"}`,
	} {
		w = boundaryRequest(f.server.AdminHandler(), "POST", path, f.owner, body)
		if w.Code != 400 {
			t.Fatalf("unambiguous request required: %d %s", w.Code, w.Body.String())
		}
	}
	w = boundaryRequest(f.server.AdminHandler(), "GET", path+"/history", f.owner, "")
	if w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatal("malformed attempts changed history", w.Code, w.Body.String())
	}
}
