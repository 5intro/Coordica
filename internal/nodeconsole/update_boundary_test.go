package nodeconsole

import (
	"context"
	"net/http/httptest"
	"testing"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
)

func TestUpdateRunnerConsoleRejectsForeignOrigin(t *testing.T) {
	t.Setenv("COORDICA_UPDATE_PUBLIC_KEY", "")
	h := (&Server{Updates: selfupdate.NewManager(context.Background(), domain.APIVersion, t.TempDir())}).Handler()
	for _, tc := range []struct {
		origin, remote string
		code           int
	}{{"http://127.0.0.1:8081", "127.0.0.1:52000", 200}, {"https://foreign.example", "127.0.0.1:52000", 403}, {"", "192.0.2.1:52000", 403}} {
		r := localRequest("GET", "/api/v1/local/update", "")
		r.Header.Set("Origin", tc.origin)
		r.RemoteAddr = tc.remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("origin %s peer %s: %d want %d", tc.origin, tc.remote, w.Code, tc.code)
		}
	}
}
