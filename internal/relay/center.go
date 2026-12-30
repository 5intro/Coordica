package relay

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

var errIdle = errors.New("relay slot renewal")

// ServeCenter keeps a bounded pool of outbound offers. A reconnect only
// offers a fresh slot; it never reissues the previous HTTP request.
func ServeCenter(ctx context.Context, cfg ClientConfig, serverTLS *tls.Config, runnerHandler http.Handler) error {
	if err := cfg.ValidateCenter(); err != nil {
		return err
	}
	if serverTLS == nil || serverTLS.ServerName == "" || len(serverTLS.Certificates) != 1 || runnerHandler == nil {
		return errors.New("Center relay requires a fixed HTTPS identity and Runner handler")
	}
	host := serverTLS.ServerName
	inner := serverTLS.Clone()
	inner.NextProtos = []string{"http/1.1"}
	inner.MinVersion = max(tls.VersionTLS13, inner.MinVersion)
	inner.SessionTicketsDisabled = true
	inner.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		expect := host
		if net.ParseIP(host) != nil {
			expect = "" // TLS clients omit IP literals from SNI.
		}
		if !strings.EqualFold(hello.ServerName, expect) {
			return nil, errors.New("incorrect Center server name")
		}
		return nil, nil
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := origin("https://"+r.Host, "https")
		if err != nil || !strings.EqualFold(u.Hostname(), host) || r.URL.IsAbs() || !allowed(r) {
			http.NotFound(w, r)
			return
		}
		runnerHandler.ServeHTTP(w, r)
	})
	var workers sync.WaitGroup
	for range centerSlots {
		workers.Go(func() { cfg.offer(ctx, inner, handler) })
	}
	workers.Wait()
	return nil
}

func (cfg ClientConfig) offer(ctx context.Context, inner *tls.Config, handler http.Handler) {
	delay := time.Second
	for ctx.Err() == nil {
		ws, err := cfg.connect(ctx)
		switch err {
		case nil:
			serveOne(ctx, tls.Server(innerConn(ctx, ws), inner), handler)
			ws.CloseNow()
			delay = time.Second
		case errIdle:
			delay = time.Second
		default:
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
				delay = min(2*delay, 10*time.Second)
			}
		}
	}
}

// One HTTPS request per pair. Let net/http own parsing, disconnect
// cancellation and teardown. Do not release the slot until its handler exits.
func serveOne(ctx context.Context, conn *tls.Conn, handler http.Handler) {
	closed := make(chan struct{})
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: lifetime, WriteTimeout: lifetime,
		MaxHeaderBytes: 32 << 10, ErrorLog: log.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnState: func(_ net.Conn, s http.ConnState) {
			if s == http.StateClosed || s == http.StateHijacked {
				close(closed)
			}
		},
	}
	srv.SetKeepAlivesEnabled(false)
	_ = srv.Serve(&singleRequest{Conn: conn, closed: closed})
}

type singleRequest struct {
	net.Conn
	accepted bool
	closed   <-chan struct{}
}

func (l *singleRequest) Accept() (net.Conn, error) {
	if !l.accepted {
		l.accepted = true
		return l.Conn, nil
	}
	<-l.closed
	return nil, net.ErrClosed
}

func (l *singleRequest) Addr() net.Addr { return l.LocalAddr() }
