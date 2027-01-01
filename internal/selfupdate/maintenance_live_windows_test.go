//go:build windows

package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"coordica/internal/chatprofile"
	"golang.org/x/sys/windows"
)

func TestMaintenanceActualWindowsProcessImageArgumentsAndConnectionOwnership(t *testing.T) {
	h, image, argv, e := targetedProcess(uint32(os.Getpid()))
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(h)
	actual, e := os.Executable()
	if e != nil || !strings.EqualFold(filepath.Clean(actual), filepath.Clean(image)) || len(argv) < 1 {
		t.Fatal("actual image/argv not verified")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	c, e := net.Dial("tcp4", l.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	server, e := l.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	if e = exactLiveConnection(c, uint32(os.Getpid())); e != nil {
		t.Fatal(e)
	}
	if e = exactLiveConnection(c, 0); e == nil {
		t.Fatal("wrong process accepted")
	}
}

func TestMaintenanceSupervisorHandleCanonicalIdentity(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "coordica-updater.exe")
	if err := os.WriteFile(name, []byte("synthetic path fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(name)
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(canonical)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if !matchingSupervisorHandle(h, canonical) || matchingSupervisorHandle(h, filepath.Join(filepath.Dir(canonical), "other.exe")) {
		t.Fatal("handle path identity not bound")
	}
	// The original handle is still held; a second read is permitted, but a
	// write or delete open must remain blocked.
	for _, access := range []uint32{windows.GENERIC_WRITE, windows.DELETE} {
		x, e := windows.CreateFile(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if e == nil {
			windows.CloseHandle(x)
			t.Fatalf("write/delete open allowed while proof held: %d", access)
		}
	}
	alias := filepath.Join(dir, "alias.exe")
	if err = os.Symlink(canonical, alias); err != nil {
		t.Log("symlink creation unavailable for ordinary test account; direct identity checks passed")
		return
	}
	aliasPath, err := windows.UTF16PtrFromString(alias)
	if err != nil {
		t.Fatal(err)
	}
	link, err := windows.CreateFile(aliasPath, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return
	} // OS refused the unsafe open itself.
	defer windows.CloseHandle(link)
	if verifiedSupervisorHandlePath(link, alias) {
		t.Fatal("reparse point accepted")
	}
}

// The real current CLI is built from the checked-out source, not an arbitrary
// executable named coordica.exe. The test supplies its verified digest as the
// synthetic source/target manifest value; production still requires signed
// manifest bytes or a pinned official release.
func TestMaintenanceNativeChatIndependence(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	peerDir, targetDir, dataDir, supervisorDir := filepath.Join(root, "peer"), filepath.Join(root, "target"), filepath.Join(root, "data"), filepath.Join(root, "supervisor")
	for _, dir := range []string{peerDir, targetDir, dataDir, supervisorDir} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(peerDir, "coordica.exe")
	buildCtx, cancelBuild := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancelBuild()
	build := exec.CommandContext(buildCtx, "go", "build", "-buildvcs=false", "-o", exe, "./cmd/coordica")
	build.Dir, err = filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("native CLI build: %v %s", e, out)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binary)
	hashes := []string{hex.EncodeToString(sum[:])}

	// A read-only synthetic API deliberately holds one real client's request
	// open during classification. The same live MCP then answers afterward.
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var calls atomic.Int32
	credentialID, token := "client_"+strings.Repeat("a", 32), "chat_"+strings.Repeat("b", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method != "GET" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if req.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch req.URL.Path {
		case "/api/v1/chat/identity":
			fmt.Fprintf(w, `{"id":%q,"chat_scope":"center","revoked":false}`, credentialID)
		case "/api/v1/chat/overview":
			if calls.Add(1) == 2 {
				close(entered)
				select {
				case <-release:
				case <-req.Context().Done():
					return
				}
			}
			fmt.Fprint(w, `{"synthetic_overview":"available"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	defer unblock()
	profile := filepath.Join(peerDir, "profile.json")
	raw, err := json.Marshal(chatprofile.Profile{CenterURL: server.URL, CredentialID: credentialID, Token: token})
	if err != nil || chatprofile.Write(profile, raw) != nil {
		t.Fatal("cannot prepare synthetic limited profile")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "mcp", "--chat-profile", profile)
	cmd.Dir = peerDir
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		unblock()
		input.Close()
		if err := cmd.Wait(); err != nil && !t.Failed() {
			t.Error("synthetic MCP did not exit normally")
		}
	}()
	reader := json.NewDecoder(output)
	send := func(raw string) {
		t.Helper()
		if _, err := fmt.Fprintln(input, raw); err != nil {
			t.Fatal("cannot send synthetic MCP request")
		}
	}
	read := func(expect string) {
		t.Helper()
		var response json.RawMessage
		if err := reader.Decode(&response); err != nil || !strings.Contains(string(response), expect) {
			t.Fatalf("synthetic MCP response missing or invalid: expected %q, overview calls=%d", expect, calls.Load())
		}
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"maintenance-fixture","version":"1"}}}`)
	read("coordica")
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	query := func(id int) {
		send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"get_project_overview","arguments":{}}}`, id))
	}
	query(2)
	read("synthetic_overview")

	check := func(target, data string, want string) {
		t.Helper()
		at := time.Now()
		all, err := maintenanceSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range all {
			if p.pid == uint32(cmd.Process.Pid) {
				v := verifiedSeparateChat(p, target, data, supervisorDir, maintenanceFileID{}, maintenanceFileID{}, at, hashes)
				if v.Installation != want || (want == "separate" && v.Reason != "independent_chat_profile") {
					t.Fatalf("synthetic MCP classification: role=%s installation=%s reason=%s", v.Role, v.Installation, v.Reason)
				}
				return
			}
		}
		t.Fatal("synthetic MCP not present in snapshot")
	}
	target := filepath.Join(targetDir, "coordica.exe")
	check(target, dataDir, "separate") // idle
	check(exe, dataDir, "same")        // same install
	check(target, peerDir, "same")     // same data

	query(3)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("synthetic MCP never entered active query")
	}
	check(target, dataDir, "separate") // real request in progress
	unblock()
	read("synthetic_overview")
	query(4)
	read("synthetic_overview")
}
