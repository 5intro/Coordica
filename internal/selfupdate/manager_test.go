package selfupdate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func awaitState(t *testing.T, m *Manager, state string) Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s := m.Status()
		if s.State == state {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("wanted %s, got %+v", state, m.Status())
	return Status{}
}
func TestManagerChecksButNeverStagesWithoutExplicitMatchingOffer(t *testing.T) {
	raw, pub, manifest, b, now := fixture(t)
	var artifacts atomic.Int32
	c := Client()
	c.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		content := string(raw)
		if r.URL.String() == releaseRoot+"download/"+manifest.Tag+"/"+manifest.Artifacts[0].Name {
			artifacts.Add(1)
			content = "fixture"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(content)), Header: make(http.Header), Request: r}, nil
	})
	m := newManager(t.Context(), c, pub, b, "v1", t.TempDir(), func() time.Time { return now })
	s := awaitState(t, m, "available")
	if artifacts.Load() != 0 {
		t.Fatal("automatic install/download")
	}
	if _, err := m.StartStage("wrong"); err == nil {
		t.Fatal("accepted wrong offer")
	}
	if _, err := m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	s = awaitState(t, m, "staged")
	if artifacts.Load() != 1 || !strings.Contains(s.Message, "尚未替换") {
		t.Fatalf("unexpected stage receipt %+v, downloads %d", s, artifacts.Load())
	}
}
func TestUpdateHTTPRequiresLocalHeaderAndExactInput(t *testing.T) {
	m := newManager(context.Background(), Client(), nil, Build{}, "v1", t.TempDir(), time.Now)
	for _, tc := range []struct {
		method, path, body, marker string
		code                       int
	}{{"GET", "/api/v1/local/update", "", "", 200}, {"POST", "/api/v1/local/update/check", "{}", "", 403}, {"POST", "/api/v1/local/update/check", `{"url":"https://other"}`, "1", 400}, {"POST", "/api/v1/local/update/stage", `{"offer_id":"wrong"}`, "1", 409}, {"POST", "/api/v1/local/update/install", "{}", "1", 409}} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("X-Coordica-Local", tc.marker)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		m.HTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("%s %s: %d want %d", tc.method, tc.path, w.Code, tc.code)
		}
	}
}

func TestManagerManagedActivationRequiresExplicitRetryAfterBlocked(t *testing.T) {
	raw, pub, manifest, b, now := fixture(t)
	var attempts, downloads atomic.Int32
	c := Client()
	c.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		content := string(raw)
		if r.URL.String() == releaseRoot+"download/"+manifest.Tag+"/"+manifest.Artifacts[0].Name {
			downloads.Add(1)
			content = "fixture"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(content)), Header: make(http.Header), Request: r}, nil
	})
	m := newManager(t.Context(), c, pub, b, "v1", t.TempDir(), func() time.Time { return now })
	m.EnableActivation(func(id string, signed []byte, path string) error { attempts.Add(1); return errors.New("active work") })
	s := awaitState(t, m, "available")
	if !s.CanActivate {
		t.Fatal("managed activation not shown")
	}
	if _, err := m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	awaitState(t, m, "staged")
	if _, err := m.StartStage(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if attempts.Load() != 1 || downloads.Load() != 1 {
		t.Fatal("download retry activated again")
	}
	if _, err := m.RetryActivation(s.Offer.ID); err != nil {
		t.Fatal(err)
	}
	awaitState(t, m, "staged")
	if attempts.Load() != 2 || downloads.Load() != 1 {
		t.Fatal("retry did not preserve original verified offer")
	}
}
