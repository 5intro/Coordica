package relay

import (
	"bytes"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestTwoTenantsSameInnerOriginAndLargeResponse(t *testing.T) {
	f := newFixture(t)
	var hits atomic.Int32
	sample := bytes.Repeat([]byte("fixture-bundle"), 100000)
	for _, i := range []int{0, 2} {
		f.center(t, i, func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil || r.Method != http.MethodGet || r.URL.Path != "/api/v1/runs/fake/input.bundle" ||
				r.Header.Get("Authorization") != "Bearer fixture" || r.Host != "center.invalid:8443" {
				t.Error("expected authenticated Runner request inside Center TLS")
				http.Error(w, "bad request", 400)
				return
			}
			hits.Add(1)
			w.Header().Set("X-Fixture", string(rune('A'+i)))
			w.Write(sample)
		})
	}
	for _, i := range []int{1, 3, 1} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, serviceURL+"/api/v1/runs/fake/input.bundle", nil)
		check(t, err)
		req.Header.Set("Authorization", "Bearer fixture")
		res, err := f.runner(t, i).Do(req)
		check(t, err)
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		check(t, err)
		if !bytes.Equal(data, sample) || res.Header.Get("X-Fixture") != string(rune('A'+i-1)) {
			t.Fatal("wrong tenant or corrupted bundle")
		}
	}
	if hits.Load() != 3 {
		t.Fatalf("got %d requests", hits.Load())
	}
}
