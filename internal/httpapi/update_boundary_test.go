package httpapi

import (
	"context"
	"net/http"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
)

func TestUpdateRoutesRequireOwnerAndNeverAcceptRunnerListener(t *testing.T) {
	t.Setenv("COORDICA_UPDATE_PUBLIC_KEY", "")
	f := newBoundaryFixture(t)
	f.server.Updates = selfupdate.NewManager(context.Background(), domain.APIVersion, t.TempDir())
	for _, tc := range []struct {
		handler http.Handler
		token   string
		code    int
	}{{f.server.AdminHandler(), f.owner, 200}, {f.server.AdminHandler(), f.node.Token, 403}, {f.server.AdminHandler(), "", 401}, {f.server.RunnerHandler(), f.owner, 404}, {f.server.RunnerHandler(), f.node.Token, 404}} {
		if w := boundaryRequest(tc.handler, "GET", "/api/v1/local/update", tc.token, ""); w.Code != tc.code {
			t.Fatalf("update route code %d want %d", w.Code, tc.code)
		}
	}
}
