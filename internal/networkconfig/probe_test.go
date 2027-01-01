package networkconfig

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNetworkProbeClassifiesTLSWithoutDisablingVerification(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	t.Setenv("COORDICA_GIT_PROXY_MODE", "direct")
	result := probeTransport(context.Background(), Git, server.URL)
	if result.Code != "tls" {
		t.Fatal(result)
	}
}
