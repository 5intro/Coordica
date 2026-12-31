package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/agent"
	"coordica/internal/domain"
)

func changeDSHForTest(r *Runner, ctx context.Context, path string) dshCLIChangeResult {
	req := dshCLIChange{ctx: ctx, executable: path, result: make(chan dshCLIChangeResult, 1)}
	r.decideDSHCLIChange(req)
	return <-req.result
}
func TestDSHCLIOnlyChangesExplicitPathForDirectAndRelayConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
	defer server.Close()
	for _, relay := range []bool{false, true} {
		r := testRunner(t, server)
		if relay {
			// Persist synthetic paired relay metadata without connecting.
			r.config.CenterURL = ""
			r.config.Relay = &RelayRoute{CenterURL: "https://center.invalid", ConfigFile: filepath.Join(r.config.DataDir, "relay.json"), CertificatePEM: "fixture"}
		}
		if err := writePrivateJSON(filepath.Join(r.config.DataDir, "runner.json"), r.Config()); err != nil {
			t.Fatal(err)
		}
		original := r.Config()
		path := filepath.Join(r.config.DataDir, "含 空格", "dsh.cmd")
		got := changeDSHForTest(r, t.Context(), path)
		if got.err != nil || got.status.Override != path || got.status.Status != "pending" {
			t.Fatalf("save %+v", got)
		}
		read, err := Load(r.config.DataDir)
		if err != nil {
			t.Fatal(err)
		}
		expected := original
		expected.Executables = map[string]string{}
		for k, v := range original.Executables {
			expected.Executables[k] = v
		}
		expected.Executables["dsh"] = path
		if !reflect.DeepEqual(read, expected) {
			t.Fatal("unrelated persisted config changed")
		}
		r.active["run"] = true
		if got := changeDSHForTest(r, t.Context(), ""); got.err == nil {
			t.Fatal("active task config changed")
		}
		delete(r.active, "run")
		if got := changeDSHForTest(r, t.Context(), path); got.err != nil || got.status.Status != "pending" {
			t.Fatal("same override did not request probe")
		}
		if got := changeDSHForTest(r, t.Context(), ""); got.err != nil {
			t.Fatal(got.err)
		}
		read, err = Load(r.config.DataDir)
		if err != nil || read.Executables["dsh"] != "" || read.NodeID != original.NodeID || read.Token != original.Token {
			t.Fatal("clear lost identity")
		}
	}
}

func TestDSHProbeOnlyIdleAndSafeCenterProjection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.dshCLI.async = true
	explicit := filepath.Join(r.config.DataDir, "private path", "dsh.cmd")
	r.config.Executables["dsh"] = explicit
	r.dshCLI.resolve = func(string) agent.LocalExecutableResolution {
		return agent.LocalExecutableResolution{Path: explicit, Source: "explicit", Code: "ready"}
	}
	r.dshCLI.probe = func(_ context.Context, got string) agent.Capability {
		if got != explicit {
			t.Error("explicit path changed")
		}
		return agent.Capability{Tool: "dsh", Executable: explicit, ExecutableSource: "explicit", DiscoveryCode: "ready", Available: true, Structured: true, Version: "DSH 1.2.3 PATH_SECRET", Detail: "PRIVATE_ENV", Approvals: "PRIVATE_TOKEN"}
	}
	_ = r.runnerCapabilities(t.Context(), false)
	if r.dshCLI.probing {
		t.Fatal("active Runner began discovery")
	}
	_ = r.runnerCapabilities(t.Context(), true)
	if !r.dshProbeBlocksAdmission() {
		t.Fatal("probe not fenced")
	}
	r.dshCLI.workers.Wait()
	caps := r.runnerCapabilities(t.Context(), true)
	if r.dshProbeBlocksAdmission() {
		t.Fatal("stopped probe left guard")
	}
	view := r.DSHCLIStatus()
	if view.Status != "ready" || view.ResolvedPath != explicit {
		t.Fatal("local path missing")
	}
	raw, _ := json.Marshal(caps)
	for _, secret := range []string{"private path", "PATH_SECRET", "PRIVATE_ENV", "PRIVATE_TOKEN"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("center projection leaked", secret)
		}
	}
	if err := domain.ValidateCapabilities(caps); err != nil {
		t.Fatal(err)
	}
	legacy := legacyDSHCapabilities(caps)
	for _, c := range legacy {
		if c.Tool == "dsh" && (c.Available || c.DiscoveryCode != "" || c.ExecutableSource != "") {
			t.Fatal("legacy DSH capability selectable")
		}
	}
}

func TestDSHUnknownDiscoveryBlocksRestartAndChange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, nil) }))
	defer server.Close()
	r := testRunner(t, server)
	r.dshCLI.async = true
	r.dshCLI.resolve = func(string) agent.LocalExecutableResolution {
		return agent.LocalExecutableResolution{Path: "fixture", Code: "ready"}
	}
	r.dshCLI.probe = func(context.Context, string) agent.Capability {
		return agent.Capability{Tool: "dsh", DiscoveryTreeUnknown: true, DiscoveryCode: "acp_handshake_failed"}
	}
	r.runnerCapabilities(t.Context(), true)
	r.dshCLI.workers.Wait()
	r.runnerCapabilities(t.Context(), true)
	if !r.dshProbeBlocksAdmission() || r.DSHCLIStatus().Code != "probe_stop_unknown" {
		t.Fatal("unknown discovery no guard")
	}
	if _, err := os.Stat(filepath.Join(r.config.DataDir, "dsh-discovery-unknown.json")); err != nil {
		t.Fatal("guard lost")
	}
	restarted, err := New(r.Config())
	if err != nil {
		t.Fatal(err)
	}
	if restarted.maintenanceReady() == nil {
		t.Fatal("unknown discovery permitted re-pair/update")
	}
}
