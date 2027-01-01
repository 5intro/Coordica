package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureGitPathEnv = "COORDICA_TEST_ONLY_GIT_REDIRECT_FILE"
const fixtureHostedURL = "https://github.com/owner/repo"

type fixtureGitRedirect struct {
	Git        string `json:"git"`
	Repository string `json:"repository"`
}

// The compiled test executable doubles as a portable argv-only Git wrapper.
// No shell, Python, compilation on the target machine, global Git config or
// credential changes. The helper path is scoped to an individual nonparallel
// fixture by t.Setenv; only managed Git invocations enter this branch.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--no-pager" && os.Getenv(fixtureGitPathEnv) != "" {
		os.Exit(runFixtureGit(os.Getenv(fixtureGitPathEnv), os.Args[1:]))
	}
	os.Exit(m.Run())
}
func runFixtureGit(config string, args []string) int {
	fail := func() int { fmt.Fprintln(os.Stderr, "isolated fixture Git mapping refused"); return 90 }
	raw, err := os.ReadFile(config)
	if err != nil {
		return fail()
	}
	var fixture fixtureGitRedirect
	if err = json.Unmarshal(raw, &fixture); err != nil || !filepath.IsAbs(fixture.Git) || !filepath.IsAbs(fixture.Repository) {
		return fail()
	}
	if _, err = os.Stat(filepath.Join(fixture.Repository, "HEAD")); err != nil {
		return fail()
	}
	for i, arg := range args {
		if arg == fixtureHostedURL {
			args[i] = fixture.Repository
			continue
		}
		if strings.Contains(arg, "://") {
			return fail()
		}
	}
	// In addition to rejecting all other URLs, make every network transport
	// unavailable to the child, including URLs originating from Git config.
	// Preserve all of Coordica's original controlled per-invocation environment.
	argv := []string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", "protocol.https.allow=never", "-c", "protocol.http.allow=never", "-c", "protocol.ssh.allow=never", "-c", "protocol.git.allow=never", "-c", "protocol.ext.allow=never"}
	cmd := exec.Command(fixture.Git, append(argv, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			return exited.ExitCode()
		}
		return fail()
	}
	return 0
}
func fixtureGitExecutable(t *testing.T, git, repository string) string {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	git, err = filepath.Abs(git)
	if err != nil {
		t.Fatal(err)
	}
	repository, err = filepath.Abs(repository)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(fixtureGitRedirect{Git: git, Repository: repository})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "git-fixture.json")
	if err = os.WriteFile(config, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fixtureGitPathEnv, config)
	// This test binary is also a short-lived Git wrapper. When the parent
	// suite is built with -race, every wrapper invocation otherwise incurs
	// the race runtime's default one-second exit sleep. Only shorten that
	// child test delay; retain detection, reporting, and all other flags.
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	return binary
}
