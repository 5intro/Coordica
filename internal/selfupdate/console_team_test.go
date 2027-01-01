package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/relay"
)

func TestConsoleTeamUpdate(t *testing.T) {
	if testing.Short() || ArtifactName(runtime.GOOS+"-"+runtime.GOARCH) == "" {
		t.Skip("requires native builds on a supported release platform")
	}
	p2, current, next := buildConsoles(t)
	if runtime.GOOS != "windows" {
		t.Run("P2WaitsForPlatform", func(t *testing.T) {
			ch := newFixtureChannel(t, current, true)
			center := newTestConsole(t, ch, p2, "serve")
			center.args = append(center.args, "--listen", center.addr)
			center.start(t)
			s := center.check(t, "unavailable")
			if s.Build.Commit != p2.Commit || s.FailureCode != "incompatible" || s.Offer != nil || s.StagedOffer != nil || ch.downloads.Load() != 0 {
				t.Fatal("P2 did not wait safely on a Windows-only release")
			}
		})
	}
	t.Run("SignedStationaryCompatibilityProbe", func(t *testing.T) {
		ch := newFixtureChannel(t, next, false)
		sum := sha256.Sum256(ch.signed)
		p, e := prepareActivation(ch.signed, ch.public, time.Now(), current.Build, domain.APIVersion, hex.EncodeToString(sum[:]), current.app, next.app)
		mustFixture(t, e)
		commit, e := runPreservationProbe(t.Context(), p, domain.APIVersion, 1, domain.DeliveryOutcomeContractVersion)
		if e != nil || commit != next.Commit {
			t.Fatal("actual signed target compatibility check failed", commit, e)
		}
		if _, e = os.Lstat(filepath.Join(filepath.Dir(next.app), PreservationProbeMarker)); !os.IsNotExist(e) {
			t.Fatal("positive process exit did not settle probe marker", e)
		}
		if ch.downloads.Load() != 0 {
			t.Fatal("static compatibility probe used network")
		}
		if e := checkDigest(next.app, p.offer.Artifact.SHA256, maxArtifact); e != nil {
			t.Fatal("signed target changed during probe")
		}
	})
	t.Run("P2SupervisorDirectTLS", func(t *testing.T) { exerciseTeamUpdate(t, p2, current, false) })
	t.Run("P2RelayKeepsUnretiredClaim", func(t *testing.T) { exerciseTeamUpdate(t, p2, current, true) })
	t.Run("CurrentSupervisorRelayAndRollback", func(t *testing.T) { exerciseTeamUpdate(t, current, next, true) })
	t.Run("RunnerRollbackThenForeground", func(t *testing.T) { runnerRollbackThenForeground(t, current, next) })
}

func fixtureRelay(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "专属 中继")
	addr := netip.MustParseAddrPort(localAddress(t))
	mustFixture(t, relay.Initialize(dir, "127.0.0.1", int(addr.Port())))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- relay.ListenAndServe(ctx, filepath.Join(dir, "server.json")) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("relay did not stop")
		}
	})
	waitFixture(t, "relay", func() bool {
		conn, err := net.DialTimeout("tcp", addr.String(), time.Second)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	})
	return dir
}

func pairFixture(t *testing.T, center, node *testConsole, relayed bool) (func(), domain.ConnectionInfo, []byte) {
	t.Helper()
	args := []string{"pair", "--data", node.data, "--name", "本机 fixture"}
	for _, def := range agent.BuiltinDefinitions() {
		missing := def.ID + "=" + filepath.Join(node.home, "absent", def.ID)
		args = append(args, "--tool-executable", missing)
		center.args = append(center.args, "--leader-tool-executable", missing)
	}
	if relayed {
		dir := fixtureRelay(t)
		center.args = append(center.args, "--relay-config", filepath.Join(dir, "center.json"))
		args = append(args, "--relay-config", filepath.Join(dir, "runner.json"))
	} else {
		dir := filepath.Join(center.home, "tls")
		center.command(t, "tls", "--out", dir, "--hosts", "127.0.0.1")
		center.args = append(center.args, "--listen", localAddress(t), "--tls-cert", filepath.Join(dir, "center.crt"), "--tls-key", filepath.Join(dir, "center.key"))
	}
	stop := center.start(t)
	var info domain.ConnectionInfo
	if center.call("system/connection", nil, &info) != 200 || info.CertificateSHA256 == "" {
		t.Fatal("missing initial Center identity")
	}
	var pairing struct{ Code string }
	if center.call("pairings", map[string]string{"name": "本机 fixture"}, &pairing) != 200 || pairing.Code == "" {
		t.Fatal("no pairing grant")
	}
	ca, code := filepath.Join(node.home, "center.crt"), filepath.Join(node.home, "pair.code")
	mustFixture(t, localfile.WritePrivate(ca, []byte(info.CertificatePEM)))
	mustFixture(t, localfile.WritePrivate(code, []byte(pairing.Code)))
	node.command(t, append(args, "--center", info.RunnerURL, "--ca", ca, "--code-file", code)...)
	mustFixture(t, os.Remove(code))
	return stop, info, fixtureBytes(t, filepath.Join(node.data, "runner.json"))
}

func registeredNodeID(t *testing.T, registration []byte) string {
	t.Helper()
	var cfg struct {
		NodeID string `json:"node_id"`
	}
	mustFixture(t, json.Unmarshal(registration, &cfg))
	if cfg.NodeID == "" {
		t.Fatal("paired registration lacks node identity")
	}
	return cfg.NodeID
}

func verifyNode(t *testing.T, node *testConsole, registration []byte) {
	t.Helper()
	nodeID := registeredNodeID(t, registration)
	var state domain.NodeSnapshot
	waitFixture(t, "paired node reconnect", func() bool { return node.call("local/state", nil, &state) == 200 })
	if state.Node.ID != nodeID || !bytes.Equal(fixtureBytes(t, filepath.Join(node.data, "runner.json")), registration) {
		t.Fatal("paired identity changed")
	}
}

func rollbackFixture(t *testing.T, center *testConsole, old, next consoleBuild) {
	t.Helper()
	probe, fail := filepath.Join(center.data, "probe"), filepath.Join(center.home, "fail-"+next.tag)
	mustFixture(t, localfile.WritePrivate(probe, []byte("original")))
	mustFixture(t, os.WriteFile(fail, nil, 0600))
	center.update(t, "stage", next)
	r := center.awaitResult(t, "rolled_back", old, next)
	for file, want := range map[string]string{
		probe: "original",
		filepath.Join(r.DataBackup, "data", "probe"): "original",
		filepath.Join(r.FailedData, "probe"):         "failed",
	} {
		mustFixture(t, localfile.CheckPrivate(file))
		if string(fixtureBytes(t, file)) != want {
			t.Fatal("data rollback lost evidence")
		}
	}
	mustFixture(t, os.Remove(fail))
}

// The current Center provisions one separate, disabled local execution node
// on startup. Pin the remote registration by ID; ordering and the visible
// display name are not identities. The legacy P2 Center has no local node.
func teamNodes(t *testing.T, snapshot domain.Snapshot, remoteID string, wantLocal bool) (remote, local domain.Node) {
	t.Helper()
	want := 1
	if wantLocal {
		want++
	}
	if len(snapshot.Nodes) != want || len(snapshot.Runs) != 0 {
		t.Fatalf("unexpected Center state: nodes=%d (want %d) runs=%d", len(snapshot.Nodes), want, len(snapshot.Runs))
	}
	for _, n := range snapshot.Nodes {
		switch {
		case n.ID == remoteID && !n.LocalCenter && remote.ID == "":
			remote = n
		case wantLocal && n.LocalCenter && n.ID != "" && n.ID != remoteID && local.ID == "":
			local = n
		default:
			t.Fatal("unexpected, duplicate or misclassified node identity")
		}
	}
	if remote.ID != remoteID || remote.Revoked {
		t.Fatal("paired remote identity is missing or revoked")
	}
	if wantLocal && (local.ID == "" || !local.DisabledNewWork || !local.SchedulingConfigured || local.Revoked) {
		t.Fatal("embedded Center identity missing or not safely disabled")
	}
	return remote, local
}

func verifyTeamNodes(t *testing.T, center *testConsole, remoteID string, wantLocal bool, localID string) (domain.Snapshot, domain.Node, domain.Node) {
	t.Helper()
	var snapshot domain.Snapshot
	waitFixture(t, "Center team snapshot", func() bool { return center.call("state", nil, &snapshot) == 200 })
	remote, local := teamNodes(t, snapshot, remoteID, wantLocal)
	if localID != "" && local.ID != localID {
		t.Fatal("embedded Center identity changed")
	}
	if _, err := os.Stat(filepath.Join(center.data, "local-agent", "claim.json")); !os.IsNotExist(err) {
		t.Fatal("disabled embedded node created a claim")
	}
	for _, event := range snapshot.Events {
		if event.Kind == "run.claim.retired" && event.ObjectID != remoteID {
			t.Fatal("unexpected retirement outside the paired remote claim")
		}
	}
	return snapshot, remote, local
}

// No project is admitted: the Runner persists an unanswered claim. Maintenance
// must keep that exact claim over an outage and retire it at the paired Center.
func exerciseTeamUpdate(t *testing.T, old, next consoleBuild, relayed bool) {
	t.Helper()
	ch := newFixtureChannel(t, next, false)
	center, node := newTestConsole(t, ch, old, "serve"), newTestConsole(t, ch, old, "runner")
	stopCenter, identity, registration := pairFixture(t, center, node, relayed)
	stopNode := node.start(t)
	verifyNode(t, node, registration)
	remoteID := registeredNodeID(t, registration)
	_, _, initialLocal := verifyTeamNodes(t, center, remoteID, old.tag != "vFixtureP2", "")
	claim := filepath.Join(node.data, "claim.json")
	waitFixture(t, "unanswered claim", func() bool { _, err := os.Stat(claim); return err == nil })
	before := fixtureBytes(t, claim)
	stopCenter()
	stopNode()
	stopNode = node.start(t)
	node.update(t, "stage", next)
	assertClaimBlocked(t, node, old, before)
	center.start(t)
	verifyNode(t, node, registration)
	verifyTeamNodes(t, center, remoteID, old.tag != "vFixtureP2", initialLocal.ID)
	if relayed && old.tag != "vFixtureP2" {
		rollbackFixture(t, center, old, next)
		verifyNode(t, node, registration)
		verifyTeamNodes(t, center, remoteID, true, initialLocal.ID)
	}
	center.update(t, "stage", next)
	c := center.awaitResult(t, "ready", old, next)
	mustFixture(t, localfile.CheckPrivate(filepath.Join(c.DataBackup, "data", "owner.token")))
	var info domain.ConnectionInfo
	if center.call("system/connection", nil, &info) != 200 || info.CertificateSHA256 != identity.CertificateSHA256 || info.BuildCommit != next.Commit {
		t.Fatal("Center identity or running commit mismatch after upgrade")
	}
	verifyNode(t, node, registration)
	_, _, upgradedLocal := verifyTeamNodes(t, center, remoteID, true, initialLocal.ID)
	if !bytes.Equal(before, fixtureBytes(t, claim)) {
		t.Fatal("reconnect abandoned the original claim")
	}
	node.update(t, "install", next)
	if relayed && old.tag == "vFixtureP2" {
		// The old Runner does not allow claim-retire on its relay transport.
		// Updating just the Center cannot settle that outstanding claim.
		assertClaimBlocked(t, node, old, before)
		verifyNode(t, node, registration)
		blockedSnapshot, _, _ := verifyTeamNodes(t, center, remoteID, true, upgradedLocal.ID)
		for _, event := range blockedSnapshot.Events {
			if event.Kind == "run.claim.retired" {
				t.Fatal("legacy relay retired an unsupported outstanding claim")
			}
		}
		if ch.downloads.Load() != 2 {
			t.Fatal("retry redownloaded the verified package")
		}
		return
	}
	r := node.awaitResult(t, "ready", old, next)
	verifyNode(t, node, registration)
	backup := filepath.Join(r.DataBackup, "data", "runner.json")
	mustFixture(t, localfile.CheckPrivate(backup))
	if !bytes.Equal(fixtureBytes(t, backup), registration) {
		t.Fatal("lost private registration in backup")
	}
	if _, err := os.Stat(filepath.Join(r.DataBackup, "data", "claim.json")); !os.IsNotExist(err) {
		t.Fatal("unsettled claim in upgrade snapshot")
	}
	snapshot, remote, _ := verifyTeamNodes(t, center, remoteID, true, upgradedLocal.ID)
	retired := 0
	for _, event := range snapshot.Events {
		if event.Kind == "run.claim.retired" {
			if event.ObjectID != remoteID {
				t.Fatal("unexpected retirement outside the paired remote claim")
			}
			retired++
		}
	}
	want := int32(2)
	if relayed {
		want++
	}
	if retired != 1 || ch.downloads.Load() != want {
		t.Fatalf("retirements=%d downloads=%d", retired, ch.downloads.Load())
	}
	// Confirm the actual app revision and distinct launching supervisor. Old
	// P2 supervisors do not emit diagnostic metadata; do not infer revision.
	var status Status
	if node.call("local/update", nil, &status) != 200 || status.Build.Commit != next.Commit || status.Trust.Source != "configured" || status.Trust.Fingerprint == "" {
		t.Fatal("updated Runner did not report actual trust and revision")
	}
	if old.tag == "vFixtureP2" {
		if status.Supervisor.State != "legacy_or_unknown" || status.Supervisor.Build != nil {
			t.Fatal("older supervisor version was invented")
		}
	} else {
		if status.Supervisor.State != "managed" || status.Supervisor.Build == nil || !status.Supervisor.Build.Clean ||
			status.Supervisor.Build.Commit == status.Build.Commit || status.Supervisor.Trust == nil ||
			status.Supervisor.Trust.Source != "configured" || status.Supervisor.Trust.Fingerprint != status.Trust.Fingerprint {
			t.Fatal("actual supervisor identity or trust handoff missing")
		}
	}
	// A normal cold restart keeps identity, credential bytes and relay
	// registration, obtains a genuinely newer heartbeat, and still reports
	// the surviving supervisor. No automatic startup or re-pair.
	oldHeartbeat := remote.LastSeen
	stopNode()
	node.start(t)
	verifyNode(t, node, registration)
	waitFixture(t, "new Runner heartbeat after cold restart", func() bool {
		var current domain.Snapshot
		if center.call("state", nil, &current) != 200 {
			return false
		}
		fresh, local := teamNodes(t, current, remoteID, true)
		if local.ID != upgradedLocal.ID {
			t.Fatal("embedded Center identity changed during remote restart")
		}
		return fresh.LastSeen.After(oldHeartbeat)
	})
	verifyTeamNodes(t, center, remoteID, true, upgradedLocal.ID)
	var restarted Status
	if node.call("local/update", nil, &restarted) != 200 || restarted.Build.Commit != next.Commit ||
		restarted.Supervisor.State != status.Supervisor.State || restarted.Trust.Fingerprint != status.Trust.Fingerprint {
		t.Fatal("cold restart changed build/supervisor/trust unexpectedly")
	}
}

func assertClaimBlocked(t *testing.T, node *testConsole, old consoleBuild, before []byte) {
	t.Helper()
	var blocked Status
	waitFixture(t, "unsettled maintenance refusal", func() bool {
		blocked = Status{}
		return node.call("local/update", nil, &blocked) == 200 && blocked.State == "staged"
	})
	if blocked.RestartConfirmed || blocked.Build.Commit != old.Commit || blocked.StagedOffer == nil ||
		!bytes.Equal(before, fixtureBytes(t, filepath.Join(node.data, "claim.json"))) {
		t.Fatal("update lost or bypassed the original receipt")
	}
	if _, err := os.Stat(node.target + ".update.pending"); !os.IsNotExist(err) {
		t.Fatal("unexpected activation with an unsettled claim")
	}
}

func runnerRollbackThenForeground(t *testing.T, old, next consoleBuild) {
	t.Helper()
	ch := newFixtureChannel(t, next, false)
	center, node := newTestConsole(t, ch, old, "serve"), newTestConsole(t, ch, old, "runner")
	_, _, registration := pairFixture(t, center, node, true)
	stopNode := node.start(t)
	verifyNode(t, node, registration)
	rollbackFixture(t, node, old, next)
	verifyNode(t, node, registration)
	var state domain.NodeSnapshot
	if node.call("local/state", nil, &state) != 200 {
		t.Fatal("no state after rollback")
	}
	heartbeat := state.Node.LastSeen
	stopNode()
	stopForeground := node.startForeground(t)
	verifyNode(t, node, registration)
	waitFixture(t, "new heartbeat following Runner rollback and cold launch", func() bool {
		var current domain.NodeSnapshot
		return node.call("local/state", nil, &current) == 200 && current.Node.ID == state.Node.ID && current.Node.LastSeen.After(heartbeat)
	})
	var s Status
	waitFixture(t, "foreground signed offer", func() bool { return node.call("local/update", nil, &s) == 200 && s.State == "available" })
	if s.Build.Commit != old.Commit || s.CanActivate || s.Supervisor.State != "foreground" || s.Trust.Source != "configured" {
		t.Fatalf("unexpected foreground diagnostics %+v", s)
	}
	if node.call("local/update/stage", map[string]string{"offer_id": s.Offer.ID}, &Status{}) != 202 {
		t.Fatal("foreground download failed")
	}
	waitFixture(t, "foreground verified staging", func() bool { return node.call("local/update", nil, &s) == 200 && s.State == "staged" })
	if s.RestartConfirmed || s.CanActivate || s.Build.Commit != old.Commit || node.call("local/update/install", map[string]string{"offer_id": s.Offer.ID}, &Status{}) != 409 {
		t.Fatal("ordinary foreground allowed activation")
	}
	verifyNode(t, node, registration)
	stopForeground()
}
