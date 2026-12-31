package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/httpapi"
	"coordica/internal/store"
)

func TestEmbeddedCenterRunnerPrivateLoopbackAndPresence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := app.New(db, dir)
	tokenPath, err := s.Bootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ownerRaw, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	overrides := map[string]string{}
	for _, def := range agent.BuiltinDefinitions() {
		overrides[def.ID] = filepath.Join(dir, "absent-tool", def.ID)
	}
	e, err := newEmbeddedCenterRunner(ctx, s, &httpapi.Server{Service: s}, dir, nil, overrides, func(h http.Handler) http.Handler { return h })
	if err != nil {
		t.Fatal(err)
	}
	defer e.endpoint.listener.Close()
	go e.endpoint.server.Serve(e.endpoint.listener)
	defer e.endpoint.server.Close()
	e.active.Store(true)
	done := make(chan struct{})
	go func() { defer close(done); e.run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second * 5):
			t.Error("embedded worker failed to stop")
		}
	}()
	get := func(token, path string) int {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+e.endpoint.listener.Addr().String()+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if get("", "/api/v1/runner/state") != 403 || get(stringTrim(ownerRaw), "/api/v1/runner/state") != 403 {
		t.Fatal("private listener accepted other actor")
	}
	if get(e.r.Config().Token, "/api/v1/state") == 200 {
		t.Fatal("embedded node token reached Owner data")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		snapshot, err := s.Snapshot(ctx, app.Actor{ID: "owner", Role: "owner"})
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Nodes) == 1 && snapshot.Nodes[0].LocalCenter && snapshot.Nodes[0].DisabledNewWork && !snapshot.Nodes[0].LastSeen.IsZero() {
			if snapshot.Nodes[0].ID != e.r.Config().NodeID || len(snapshot.Runs) != 0 {
				t.Fatal("wrong local identity or unexpected run")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("embedded presence did not arrive")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err = os.Stat(filepath.Join(dir, "local-agent", "claim.json")); !os.IsNotExist(err) {
		t.Fatal("disabled host persisted new claim")
	}
	// The same local identity remains on a later boot without external pairing;
	// no extra credential or external role is provisioned.
	a, err := s.EnsureCenterLocalNode(ctx, "restarted", "test")
	if err != nil || a.NodeID != e.r.Config().NodeID || a.Token != e.r.Config().Token {
		t.Fatal("identity drift", err)
	}
}

func TestServeStartsLocalCenterHostByDefault(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dir := t.TempDir()
	address := freeAddress(t)
	args := []string{"--data", dir, "--listen", address, "--console-listen", address}
	for _, def := range agent.BuiltinDefinitions() {
		args = append(args, "--leader-tool-executable", def.ID+"="+filepath.Join(dir, "absent-tool", def.ID))
	}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, args) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("Center failed to stop")
		}
	}()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(8 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("default Center local host not visible")
		}
		raw, err := os.ReadFile(filepath.Join(dir, "owner.token"))
		if err == nil {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/api/v1/state", nil)
			req.Header.Set("Authorization", "Bearer "+stringTrim(raw))
			resp, e := client.Do(req)
			if e == nil {
				var snap domain.Snapshot
				err = json.NewDecoder(resp.Body).Decode(&snap)
				resp.Body.Close()
				if resp.StatusCode == 200 && err == nil && len(snap.Nodes) == 1 && snap.Nodes[0].LocalCenter && !snap.Nodes[0].LastSeen.IsZero() {
					if !snap.Nodes[0].DisabledNewWork || len(snap.Runs) != 0 {
						t.Fatal("default host admitted work")
					}
					break
				}
			}
		}
		select {
		case err := <-done:
			t.Fatalf("Center exited early: %v", err)
		default:
		}
		time.Sleep(30 * time.Millisecond)
	}
}
