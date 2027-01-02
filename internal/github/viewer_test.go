package github

import (
	"context"
	"coordica/internal/localfile"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuthenticatedViewerIDBoundedReadOnly(t *testing.T) {
	tok := filepath.Join(t.TempDir(), "private-token")
	if e := localfile.WritePrivate(tok, []byte("fixture-token")); e != nil {
		t.Fatal(e)
	}
	var mode string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/user" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Error("unexpected request")
			w.WriteHeader(400)
			return
		}
		switch mode {
		case "denied":
			w.WriteHeader(401)
			w.Write([]byte("secret response"))
			return
		case "oversize":
			w.Write([]byte(strings.Repeat("x", 4<<20+1)))
			return
		case "bot":
			json.NewEncoder(w).Encode(map[string]any{"id": 11, "type": "Bot"})
			return
		case "negative":
			json.NewEncoder(w).Encode(map[string]any{"id": -1, "type": "User"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": 11, "type": "User", "login": "not required", "email": "secret response"})
	}))
	defer srv.Close()
	c := &Client{repository: "owner/repo", tokenFile: tok, baseURL: srv.URL, http: srv.Client()}
	id, e := c.AuthenticatedViewerID(context.Background())
	if e != nil || id != 11 {
		t.Fatal(id, e)
	}
	for _, m := range []string{"denied", "oversize", "bot", "negative"} {
		mode = m
		id, e = c.AuthenticatedViewerID(context.Background())
		if id != 0 || e == nil || strings.Contains(e.Error(), "secret") || strings.Contains(e.Error(), "fixture-token") {
			t.Fatal(m, id, e)
		}
	}
	if calls != 5 {
		t.Fatal(calls)
	}
}
