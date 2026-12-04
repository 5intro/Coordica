package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"coordica/internal/apiclient"
	"coordica/internal/domain"
	"coordica/internal/nodeconsole"
	"coordica/internal/runner"
)

func TestRuntimeSessionDshPairedReadbackScope(t *testing.T) {
	f := newDshCLIFixture(t)
	var revoked atomic.Bool
	center := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/runner/state" {
			t.Errorf("unexpected Center request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var node string
		switch r.Header.Get("Authorization") {
		case "Bearer paired-a":
			node = "node-a"
		case "Bearer paired-b":
			node = "node-b"
		}
		if node == "" || node == "node-a" && revoked.Load() {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(domain.Problem{Code: "forbidden"})
			return
		}
		fmt.Fprintf(w, "{\"api_version\":%q,\"node\":{\"id\":%q}}", domain.APIVersion, node)
	}))
	defer center.Close()
	runnerDir := filepath.Join(f.root, "runner")
	if err := os.Mkdir(runnerDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeDshCLIFixtureJSON(t, filepath.Join(runnerDir, "runner.json"),
		runner.Config{CenterURL: center.URL, NodeID: "node-a", Token: "paired-a"})
	firstInput := dshCLITestInput(t, f.root, "input-first.txt", "paired first")
	secondInput := dshCLITestInput(t, f.root, "input-second.txt", "paired second")
	first := f.successful(t, "start", "", "--paired-runner-data", runnerDir, "--title", "paired DSH receipt", "--input-file", firstInput)
	f.failed(t, "resume", "", "--release", first.ReleaseID, "--input-file", secondInput)
	f.methods(t, dshFirstTurnWire)
	second := f.successful(t, "resume", "", "--paired-runner-data", runnerDir, "--release", first.ReleaseID, "--input-file", secondInput)
	f.methods(t, dshFirstTurnWire+dshSecondTurnWire)

	read := func(centerURL, node, credential string) *httptest.ResponseRecorder {
		t.Helper()
		api, err := apiclient.New(centerURL, credential, "")
		if err != nil {
			t.Fatal(err)
		}
		reader, err := pairedDshResults(f.data, node, api)
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/local/dsh-results", nil)
		request.RemoteAddr = "127.0.0.1:40000"
		(&nodeconsole.Server{DshResults: reader}).Handler().ServeHTTP(response, request)
		return response
	}
	ok := read(center.URL, "node-a", "paired-a")
	var view nodeconsole.DshResults
	if ok.Code != http.StatusOK || json.Unmarshal(ok.Body.Bytes(), &view) != nil || view.NodeID != "node-a" ||
		view.BindingID != first.BindingID || view.RunID != first.RunID || view.TaskID != first.TaskID ||
		view.BindingGeneration != second.BindingGeneration || view.State != "released" || view.Outcome != "stopped" || len(view.Turns) != 2 {
		t.Fatalf("paired results did not read the original binding correctly: %d %s", ok.Code, ok.Body)
	}
	if view.Turns[0].Ordinal != 1 || view.Turns[1].Ordinal != 2 ||
		view.Turns[0].BindingGeneration != first.BindingGeneration || view.Turns[1].BindingGeneration != second.BindingGeneration ||
		view.Turns[0].OpenCommandID == view.Turns[1].OpenCommandID ||
		view.Turns[0].ReleaseCommandID != first.ReleaseID || view.Turns[1].ReleaseCommandID != second.ReleaseID ||
		view.Turns[0].RequestID != 3 || view.Turns[1].RequestID != 3 {
		t.Fatal("results were not distinguished by generation and ordinal")
	}
	if bytes.Contains(ok.Body.Bytes(), []byte("paired-a")) || bytes.Contains(ok.Body.Bytes(), []byte("fixture-answer")) ||
		bytes.Contains(ok.Body.Bytes(), []byte(dshCLINativeID)) {
		t.Fatal("local receipt exposed a credential, native identity or private answer")
	}
	otherCenter := httptest.NewServer(center.Config.Handler)
	defer otherCenter.Close()
	for _, wrong := range []struct{ url, node, credential string }{
		{center.URL, "node-b", "paired-b"},
		{center.URL, "node-a", "paired-b"},
		{otherCenter.URL, "node-a", "paired-a"},
	} {
		if blocked := read(wrong.url, wrong.node, wrong.credential); blocked.Code != http.StatusForbidden ||
			bytes.Contains(blocked.Body.Bytes(), []byte(first.BindingID)) {
			t.Fatal("a different pairing received this receipt")
		}
	}
	revoked.Store(true)
	if blocked := read(center.URL, "node-a", "paired-a"); blocked.Code != http.StatusForbidden ||
		bytes.Contains(blocked.Body.Bytes(), []byte(first.BindingID)) {
		t.Fatal("revoked node received the local receipt")
	}
	f.methods(t, dshFirstTurnWire+dshSecondTurnWire)
}
