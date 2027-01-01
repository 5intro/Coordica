package networkconfig

import (
	"net/http"
	"testing"
)

func TestHTTPProxySelection(t *testing.T) {
	profile := map[string]string{"HTTPS_PROXY": "http://release.invalid:8080", "HTTP_PROXY": "http://plain.invalid:8080", "NO_PROXY": "localhost,.internal.example,10.0.0.0/8,other.example:8443"}
	for _, tc := range []struct{ url, want string }{
		{"https://github.com/5intro/Coordica", "release.invalid:8080"},
		{"http://github.com/", "plain.invalid:8080"},
		{"https://localhost/", ""}, {"https://127.0.0.1/", ""}, {"https://[::1]/", ""},
		{"https://build.internal.example/", ""}, {"https://10.8.1.2/", ""}, {"https://other.example:8443/", ""},
		{"https://other.example/", "release.invalid:8080"},
	} {
		req, _ := http.NewRequest("GET", tc.url, nil)
		got, err := HTTPProxy(profile)(req)
		if err != nil {
			t.Fatal(err)
		}
		host := ""
		if got != nil {
			host = got.Host
		}
		if host != tc.want {
			t.Fatalf("%s: %s != %s", tc.url, host, tc.want)
		}
	}
}
