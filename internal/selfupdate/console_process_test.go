package selfupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"coordica/internal/domain"
)

// The fixture starts the same foreground updater as the installation guide.
// Only the console address and the initial local pairing grant come from here.
type testConsole struct {
	home, data, target, updater, role, addr, token string
	env, args                                      []string
	client                                         *http.Client
}

func localAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	mustFixture(t, err)
	defer l.Close()
	return l.Addr().String()
}

func newTestConsole(t *testing.T, ch *fixtureChannel, b consoleBuild, role string) *testConsole {
	t.Helper()
	home := filepath.Join(t.TempDir(), "升级 验收")
	mustFixture(t, os.Mkdir(home, 0700))
	target := filepath.Join(home, "coordica"+filepath.Ext(b.app))
	mustFixture(t, os.WriteFile(target, fixtureBytes(t, b.app), 0700))
	// No ambient credentials, proxy, model CLI search path or real profile.
	env := append([]string{"HOME=" + home, "USERPROFILE=" + home, "TEMP=" + home, "TMP=" + home, "PATH=" + home}, ch.env...)
	client := &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	addr := localAddress(t)
	return &testConsole{home: home, data: filepath.Join(home, "专用 数据"), target: target, role: role,
		updater: b.updater, addr: addr, env: env, client: client, args: []string{"--console-listen", addr}}
}

func (c *testConsole) command(t *testing.T, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.target, args...)
	cmd.Dir, cmd.Env = c.home, c.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture %s: %v %s", args[0], err, out)
	}
}

func (c *testConsole) start(t *testing.T) func() {
	t.Helper()
	args := []string{"--target", c.target, "--data", c.data, "--role", c.role, "--"}
	return c.startCommand(t, exec.Command(c.updater, append(args, c.args...)...))
}

func (c *testConsole) startForeground(t *testing.T) func() {
	t.Helper()
	args := []string{c.role, "--data", c.data}
	return c.startCommand(t, exec.Command(c.target, append(args, c.args...)...))
}

func (c *testConsole) startCommand(t *testing.T, cmd *exec.Cmd) func() {
	t.Helper()
	cmd.Dir, cmd.Env = c.home, c.env
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	mustFixture(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := sync.OnceFunc(func() {
		signal := filepath.Join(c.home, "stop")
		if err := os.WriteFile(signal, nil, 0600); err != nil {
			t.Error(err)
		}
		select {
		case err := <-done:
			if err != nil || t.Failed() {
				t.Errorf("%s supervisor: %v\n%s", c.role, err, log.String())
			}
			if err := os.Remove(signal); err != nil {
				t.Error(err)
			}
		case <-time.After(30 * time.Second):
			t.Errorf("%s did not confirm shutdown", c.role)
		}
	})
	t.Cleanup(stop)
	var info domain.LocalInfo
	waitFixture(t, c.role+" startup", func() bool {
		return c.call("local/info", nil, &info) == 200 && info.Mode != ""
	})
	if c.role == "serve" && c.token == "" {
		c.token = strings.TrimSpace(string(fixtureBytes(t, filepath.Join(c.data, "owner.token"))))
	}
	return stop
}

func waitFixture(t *testing.T, label string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); {
		if check() {
			return
		}
		time.Sleep(75 * time.Millisecond)
	}
	t.Fatal("timeout waiting for " + label)
}

func (c *testConsole) call(route string, body any, out any) int {
	method := http.MethodGet
	var buf bytes.Buffer
	if body != nil {
		method = http.MethodPost
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return -1
		}
	}
	origin := "http://" + c.addr
	req, err := http.NewRequest(method, origin+"/api/v1/"+route, &buf)
	if err != nil {
		return -1
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("X-Coordica-Local", "1")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "fixture-"+route)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.client.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 2 && json.NewDecoder(res.Body).Decode(out) != nil {
		return -1
	}
	return res.StatusCode
}

func (c *testConsole) check(t *testing.T, state string) Status {
	t.Helper()
	var s Status
	if code := c.call("local/update/check", struct{}{}, &s); code != 200 {
		t.Fatalf("%s check HTTP %d", c.role, code)
	}
	waitFixture(t, c.role+" update check", func() bool { return c.call("local/update", nil, &s) == 200 && s.State != "checking" })
	if s.State != state || !s.CanActivate || !s.Build.Clean {
		t.Fatalf("unexpected %s status %+v", c.role, s)
	}
	return s
}

func (c *testConsole) update(t *testing.T, action string, target consoleBuild) {
	t.Helper()
	state := "available"
	if action == "install" {
		state = "staged"
	}
	var s Status
	if action == "stage" {
		s = c.check(t, state)
	} else if c.call("local/update", nil, &s) != 200 || s.State != state {
		t.Fatal("retry lost the staged offer")
	}
	if s.Offer == nil || s.Offer.Commit != target.Commit || s.Offer.Artifact.Platform != target.Platform {
		t.Fatalf("wrong %s offer %+v", c.role, s.Offer)
	}
	if code := c.call("local/update/"+action, map[string]string{"offer_id": s.Offer.ID}, &Status{}); code != 202 {
		t.Fatalf("%s %s HTTP %d", c.role, action, code)
	}
}

func (c *testConsole) awaitResult(t *testing.T, state string, old, target consoleBuild) stoppedActivationResult {
	t.Helper()
	want := target
	if state == "rolled_back" {
		want = old
	}
	confirmed := false
	var result stoppedActivationResult
	waitFixture(t, fmt.Sprintf("%s %s %s", c.role, want.tag, state), func() bool {
		var s Status
		if c.call("local/update", nil, &s) != 200 {
			return false
		}
		if s.RestartConfirmed && s.Offer != nil && s.Offer.Commit == target.Commit {
			confirmed = true
		}
		if s.Build.Commit != want.Commit || s.Build.Tag != want.tag || !s.Build.Clean {
			return false
		}
		if _, err := os.Stat(c.target + ".update.pending"); !os.IsNotExist(err) {
			return false
		}
		files, err := filepath.Glob(filepath.Join(c.home, ".coordica-supervision-*", "child-*", "result.json"))
		mustFixture(t, err)
		for _, file := range files {
			if readControl(filepath.Dir(file), "result.json", &result) == nil && result.State == state {
				return true
			}
		}
		return false
	})
	if !confirmed && old.tag != "vFixtureP2" {
		t.Fatal("no restart confirmation on the console")
	}
	for path, expected := range map[string]string{c.target: want.Commit, result.Backup: old.Commit} {
		b, err := readInstalledBuild(path)
		if err != nil || b.Commit != expected {
			t.Fatalf("wrong installed/backup build: %+v %v", b, err)
		}
	}
	return result
}
