package selfupdate

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// AdmissionGate covers existing HTTP and worker entry points. Start closed
// until the supervisor acknowledges actual listener readiness. Freeze succeeds
// only after all admitted mutations/calls returned; it never cancels work to
// manufacture quiescence.
type AdmissionGate struct {
	mu          sync.RWMutex
	opened      atomic.Bool
	frozen      bool
	stopStreams chan struct{}
}

func NewAdmissionGate() *AdmissionGate {
	return &AdmissionGate{stopStreams: make(chan struct{})}
}
func (g *AdmissionGate) Open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.frozen {
		g.opened.Store(true)
	}
}
func (g *AdmissionGate) Enter() (func(), bool) {
	g.mu.RLock()
	if !g.opened.Load() || g.frozen {
		g.mu.RUnlock()
		return nil, false
	}
	return g.mu.RUnlock, true
}
func (g *AdmissionGate) Wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Public health is read-only and is required during initial probe.
		// Once started, the exact status GET must also reach the normal
		// console guards and Owner authentication while Freeze holds the
		// write lock: Runner waits there for a restart receipt poll.
		if r.Method == http.MethodGet && (r.URL.Path == "/healthz" ||
			(r.URL.Path == "/api/v1/local/update" && r.URL.RawPath == "" && g.opened.Load())) {
			h.ServeHTTP(w, r)
			return
		}
		done, ok := g.Enter()
		if !ok {
			http.Error(w, "local update in progress", http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/leader/activity/stream" {
			// This existing SSE handler is read-only. Do not hold the work
			// gate for the lifetime of an open browser stream; cancel the
			// stream at the freeze boundary and drain HTTP before exit.
			done()
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			go func() {
				select {
				case <-g.stopStreams:
					cancel()
				case <-ctx.Done():
				}
			}()
			h.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		defer done()
		h.ServeHTTP(w, r)
	})
}
func (g *AdmissionGate) Freeze(ctx context.Context, check func() error) error {
	limit, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for !g.mu.TryLock() {
		select {
		case <-limit.Done():
			return errors.New("existing work has not drained")
		case <-time.After(25 * time.Millisecond):
		}
	}
	defer g.mu.Unlock()
	if !g.opened.Load() || g.frozen {
		return errors.New("already updating or not ready")
	}
	if err := limit.Err(); err != nil {
		return err
	}
	err := check()
	if err != nil && !errors.Is(err, ErrHandoffUnresolved) {
		return err
	}
	g.frozen = true
	close(g.stopStreams)
	return err
}
