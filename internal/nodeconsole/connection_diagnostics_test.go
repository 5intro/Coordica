package nodeconsole

import (
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestConnectionDiagnosticsNeverLeaksTransportDetails(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired, Detail: "private-token"}, "center_certificate_time"},
		{x509.UnknownAuthorityError{Cert: &x509.Certificate{}}, "center_certificate_invalid"},
		{&tls.CertificateVerificationError{Err: x509.HostnameError{Certificate: &x509.Certificate{}, Host: "private-token"}}, "center_certificate_invalid"},
	} {
		w := httptest.NewRecorder()
		upstreamProblem(w, &url.Error{Op: "Get", URL: "https://private-token", Err: tc.err})
		if w.Code != 502 || !strings.Contains(w.Body.String(), tc.code) || strings.Contains(w.Body.String(), "private-token") {
			t.Fatalf("unexpected diagnostic %s", w.Body.String())
		}
	}
}
