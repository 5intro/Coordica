package runner

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRunnerCancelledAuthReplyIsNormalStopOnlyDuringCancellation(t *testing.T) {
	for _, phase := range []string{"presence", "claim"} {
		for _, cancelled := range []bool{false, true} {
			name := phase + "/live-revocation"
			if cancelled {
				name = phase + "/cancelled"
			}
			t.Run(name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { t.Fatal("unexpected real request") }))
				defer server.Close()
				r := testRunner(t, server)
				calls := 0
				r.http.Transport = intentTransport(func(req *http.Request) (*http.Response, error) {
					status, body := 200, "null"
					if strings.HasSuffix(req.URL.Path, "/"+phase) {
						calls++
						if cancelled {
							cancel()
						}
						status, body = 403, `{"code":"forbidden","message":"node revoked"}`
					}
					return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
				})
				err := r.Run(ctx)
				if calls != 1 {
					t.Fatalf("unexpected auth calls %d", calls)
				}
				if cancelled {
					if err != nil {
						t.Fatalf("cancelled Runner treated stale reply as terminal failure: %v", err)
					}
				} else {
					var remote *apiError
					if !errors.As(err, &remote) || remote.Status != 403 {
						t.Fatalf("live revocation did not stop Runner: %v", err)
					}
				}
			})
		}
	}
}
