package main

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	"coordica/internal/agent"
	"coordica/internal/app"
	"coordica/internal/httpapi"
	"coordica/internal/runner"
)

// One bundled executor, same durable Runner scheduling/claim protocol; only the
// Center process provisions its identity. The private listener has no browser
// console, registration or Owner API and is reachable on loopback only.
type embeddedCenterRunner struct {
	r        *runner.Runner
	endpoint centerEndpoint
	active   atomic.Bool
}

func newEmbeddedCenterRunner(ctx context.Context, s *app.Service, api *httpapi.Server, data string, tools []agent.Definition, executables map[string]string, wrap func(http.Handler) http.Handler) (*embeddedCenterRunner, error) {
	host, _ := os.Hostname()
	name := "Center 本机"
	if host != "" {
		name += " · " + host
	}
	registered, err := s.EnsureCenterLocalNode(ctx, name, runtime.GOOS)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = listener.Close()
		}
	}()
	r, err := runner.New(runner.Config{CenterURL: "http://" + listener.Addr().String(), DataDir: filepath.Join(data, "local-agent"), Name: name, NodeID: registered.NodeID, Token: registered.Token, Capacity: 2, Tools: tools, Executables: executables})
	if err != nil {
		return nil, err
	}
	r.ReportRuntimeInfo = true
	r.LocalAdmission = func(ctx context.Context) bool { return s.CenterLocalAdmission(ctx, registered.NodeID) }
	r.OnEvent = func(event runner.Event) {
		// Do not print command output or process environment in Center logs.
		slog.Info("center local executor", "kind", event.Kind, "run", event.RunID)
	}
	scoped := api.RunnerHandler()
	onlyLocal := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), []byte("Bearer "+registered.Token)) != 1 {
			http.Error(w, "local executor authorization required", http.StatusForbidden)
			return
		}
		scoped.ServeHTTP(w, req)
	})
	ok = true
	return &embeddedCenterRunner{r: r, endpoint: centerEndpoint{listener: listener, server: consoleHTTPServer(wrap(onlyLocal))}}, nil
}

func (e *embeddedCenterRunner) run(ctx context.Context) {
	defer e.active.Store(false)
	if err := e.r.Run(ctx); err != nil && ctx.Err() == nil {
		// Other hosts keep running. Keep this identity and diagnostic state;
		// no automatic re-pair or retry loop after uncertain failure.
		slog.Warn("center local executor stopped", "status", "check local executor records and authorization")
	}
}

// Installation may proceed only once the embedded original Runner agrees its
// pending claims, spools and native process tree are settled. The existing
// Center update/HTTP gate is retained inside the same commit function.
func (e *embeddedCenterRunner) maintenance(ctx context.Context, commit func() error) error {
	if e == nil {
		return commit()
	}
	if !e.active.Load() {
		if err := e.r.StoppedMaintenanceReady(); err != nil {
			return err
		}
		return commit()
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return e.r.RequestMaintenance(wait, commit)
}
