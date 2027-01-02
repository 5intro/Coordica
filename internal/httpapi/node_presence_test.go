package httpapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestNodePresenceBeforeProjectInitialization(t *testing.T) {
	f := newBoundaryFixture(t)
	now := time.Now().UTC().Add(time.Hour)
	f.server.Service.Now = func() time.Time { return now }
	handler := f.server.RunnerHandler()
	body := `{"capabilities":[{"tool":"codex","available":true,"structured":true,"cancel":true}]}`
	w := boundaryRequest(handler, "POST", "/api/v1/runner/presence", f.node.Token, body)
	if w.Code != http.StatusOK || w.Header().Get(domain.RuntimeIdentityHeader) != "1" {
		t.Fatal("paired node cannot report before initialization or negotiate runtime telemetry", w.Code, w.Body.String())
	}
	// Keep the old body exactly one field for strict legacy readers.
	var legacy map[string]int
	if err := json.Unmarshal(w.Body.Bytes(), &legacy); err != nil || len(legacy) != 1 || legacy["delivery_outcome_version"] != domain.DeliveryOutcomeContractVersion {
		t.Fatal(legacy, err)
	}
	w = boundaryRequest(handler, "GET", "/api/v1/runner/state", f.node.Token, "")
	var state domain.NodeSnapshot
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || !state.Node.LastSeen.Equal(now) || len(state.Node.Capabilities) != 1 || len(state.Runs) != 0 {
		t.Fatal("presence did not refresh independently of work", err, w.Body.String())
	}
	before := state.Node
	for _, body := range []string{`{"capabilities":[],"node_id":"another"}`, `{"capabilities":[{"tool":"../shell"}]}`} {
		if w := boundaryRequest(handler, "POST", "/api/v1/runner/presence", f.node.Token, body); w.Code != http.StatusBadRequest || w.Header().Get(domain.RuntimeIdentityHeader) != "" {
			t.Fatal("malformed presence accepted or advertised runtime telemetry", w.Code, w.Body.String())
		}
	}
	w = boundaryRequest(handler, "GET", "/api/v1/runner/state", f.node.Token, "")
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || !reflect.DeepEqual(before, state.Node) {
		t.Fatal("rejected presence changed node", err, w.Body.String())
	}
	if w := boundaryRequest(f.server.AdminHandler(), "POST", "/api/v1/runner/presence", f.owner, body); w.Code != http.StatusNotFound {
		t.Fatal("presence exposed on owner-only listener", w.Code)
	}
}

func TestDashboardPresenceUsesCenterReceiptClock(t *testing.T) {
	f := newBoundaryFixture(t)
	receipt := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	now := receipt
	f.server.Service.Now = func() time.Time { return now }
	if w := boundaryRequest(f.server.RunnerHandler(), "POST", "/api/v1/runner/presence", f.node.Token, `{"capabilities":[]}`); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	now = receipt.Add(31 * time.Second)
	w := boundaryRequest(f.server.AdminHandler(), "GET", "/api/v1/state", f.owner, "")
	var state domain.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &state); w.Code != http.StatusOK || err != nil || state.ServerTime == nil || !state.ServerTime.Equal(now) || len(state.Nodes) != 1 || !state.Nodes[0].LastSeen.Equal(receipt) {
		t.Fatal("dashboard did not report Center clock and actual node receipt", w.Code, err)
	}
	w = boundaryRequest(f.server.AdminHandler(), "GET", "/api/v1/export", f.owner, "")
	var exported domain.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &exported); w.Code != http.StatusOK || err != nil || exported.ServerTime != nil {
		t.Fatal("presentation clock changed export", w.Code, err)
	}
}
