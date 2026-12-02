package app

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestCodexPilotRoutingPreservesOneClaimPerOwnerAcrossRestart(t *testing.T) {
	ctx := context.Background()
	f := newServiceFixture(t)
	_, err := f.s.TaskAction(ctx, f.owner, "cancel-legacy", f.task.ID, "cancel", domain.VersionRequest{ExpectedVersion: f.task.Version})
	if err != nil {
		t.Fatal(err)
	}
	win := f.recoveryNode(t, "windows-fixture", 1)
	mac := f.recoveryNode(t, "darwin-fixture", 1)
	caps := recoveryCapabilities("codex")
	req := domain.ClaimRequest{Capabilities: caps}
	for _, actor := range []Actor{win, mac} {
		if err := f.s.ReportNodePresence(ctx, actor, req); err != nil {
			t.Fatal(err)
		}
	}
	task := domain.Task{Title: "Fixture", Description: "Implement one scoped file", Acceptance: "Read matching result",
		Tool: "codex", AllowedPaths: []string{"src/windows.txt"}, MaxRunSeconds: 90, CodexPilotNodeID: win.NodeID}
	_, err = f.s.CreateTask(ctx, f.owner, "off", task)
	if err == nil || f.snapshot(t).CodexPilotRouting {
		t.Fatal("disabled pilot admitted routing")
	}
	f.s.CodexPilotRouting = true
	foreign := task
	foreign.CodexPilotNodeID = "not-paired"
	_, err = f.s.CreateTask(ctx, f.owner, "foreign", foreign)
	if err == nil {
		t.Fatal("unpaired node admitted")
	}
	taskWithRetry := task
	taskWithRetry.MaxRetries = 1
	_, err = f.s.CreateTask(ctx, f.owner, "retry", taskWithRetry)
	if err == nil {
		t.Fatal("pilot retry admitted")
	}
	create := func(key string, input domain.Task) domain.Task {
		t.Helper()
		body, err := f.s.CreateTask(ctx, f.owner, key, input)
		draft := decodeTest[domain.Task](t, body, err)
		body, err = f.s.TaskAction(ctx, f.owner, key+"-approve", draft.ID, "approve", domain.VersionRequest{ExpectedVersion: draft.Version})
		return decodeTest[domain.Task](t, body, err)
	}
	// Keep the other task missing initially so a claim by the wrong node has
	// nothing to return even when that node advertises the same harness.
	winTask := create("windows", task)
	if f.recoveryClaim(t, mac, "wrong-owner", caps) != nil {
		t.Fatal("another node claimed the pinned task")
	}
	task.CodexPilotNodeID, task.AllowedPaths = mac.NodeID, []string{"src/macos.txt"}
	macTask := create("mac", task)
	pair := []struct {
		actor Actor
		task  string
	}{{win, winTask.ID}, {mac, macTask.ID}}
	type claim struct {
		raw []byte
		err error
	}
	var wg sync.WaitGroup
	out := make([]claim, len(pair))
	base := strings.Repeat("a", 40)
	for i, item := range pair {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].raw, out[i].err = f.s.Claim(ctx, item.actor, "initial", req, base)
		}()
	}
	wg.Wait()
	got := make([]*domain.Assignment, len(pair))
	for i, item := range pair {
		got[i] = decodeTest[*domain.Assignment](t, out[i].raw, out[i].err)
		assignment := got[i]
		if assignment == nil || assignment.Task.ID != item.task || assignment.Run.NodeID != item.actor.NodeID || assignment.Run.Generation != 1 {
			t.Fatalf("invalid assignment: %+v", assignment)
		}
		if f.recoveryClaim(t, item.actor, "new-key", caps) != nil {
			t.Fatal("allocated duplicate active run")
		}
	}
	if got[0].Run.ID == got[1].Run.ID {
		t.Fatal("two nodes share a Run")
	}
	_, err = f.s.Complete(ctx, mac, "foreign-completion", got[0].Run.ID, domain.CompleteRequest{
		Generation: 1, Status: "stopped", Quiescent: true,
	})
	if err == nil {
		t.Fatal("foreign receipt accepted")
	}
	f.expireRecoveryRun(t, got[0].Run)
	db, err := store.Open(filepath.Join(f.s.Dir, "coordica.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f.s = New(db, f.s.Dir)
	f.s.Now = func() time.Time { return f.now }
	f.s.CodexPilotRouting = true
	replay, err := f.s.Claim(ctx, win, "initial", req, base)
	if err != nil || string(replay) != string(out[0].raw) {
		t.Fatalf("cached delivery changed after reopen: %v", err)
	}
	permission, err := f.s.Heartbeat(ctx, win, got[0].Run.ID, domain.HeartbeatRequest{Generation: 1})
	if err != nil || !permission.Cancel {
		t.Fatalf("expired assignment admitted on replay: %+v %v", permission, err)
	}
	f.confirmRecoveryStop(t, got[0].Run.ID, "explicit-stop")
	if f.recoveryClaim(t, win, "after-stop", caps) != nil || f.recoveryClaim(t, mac, "after-stop", caps) != nil {
		t.Fatal("disconnected work was reissued")
	}
	state := f.snapshot(t)
	if len(state.Runs) != 2 || !recoveryRun(t, state, got[0].Run.ID).Quiescent {
		t.Fatalf("restart evidence changed: %+v", state.Runs)
	}
	for _, stored := range state.Tasks {
		if stored.ID == winTask.ID {
			if _, err = f.s.TaskAction(ctx, f.owner, "resume-old", stored.ID, "resume", domain.VersionRequest{ExpectedVersion: stored.Version}); err == nil {
				t.Fatal("manual resume silently created a fresh implementation")
			}
		}
	}
}
