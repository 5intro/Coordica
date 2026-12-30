package relay

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

type serverFile struct {
	Listen   string `json:"listen"`
	Cert     string `json:"cert,omitempty"`
	Key      string `json:"key,omitempty"`
	ClientCA string `json:"client_ca,omitempty"`
	inlinePEM
	Tenants []tenant `json:"tenants"`
}

func ListenAndServe(ctx context.Context, file string) error {
	var f serverFile
	config, err := readConfig(file, &f)
	if err != nil {
		return err
	}
	address, err := netip.ParseAddrPort(f.Listen)
	if err != nil || address.Port() == 0 {
		return errors.New("relay listen must specify an IP and port")
	}
	members, err := enroll(f.Tenants)
	if err != nil {
		return err
	}
	roots, leaf, err := f.identity(config, f.ClientCA, f.Cert, f.Key, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", address.String())
	if err != nil {
		return errors.New("cannot bind relay listener")
	}
	log.Print("Coordica relay ready")
	return serve(ctx, ln, roots, leaf, members)
}

func serve(ctx context.Context, ln net.Listener, roots *x509.CertPool, leaf tls.Certificate, members map[[32]byte]*member) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	outer := &tls.Config{
		MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots,
		Certificates: []tls.Certificate{leaf}, SessionTicketsDisabled: true,
	}
	srv := &http.Server{
		Handler:           broker{ctx, members, leaf.Leaf.NotAfter},
		ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 12 * time.Second,
		WriteTimeout: 25 * time.Second, MaxHeaderBytes: 8 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	srv.SetKeepAlivesEnabled(false)
	bounded := &boundedListener{ln, make(chan struct{}, 384)}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	err := srv.Serve(tls.NewListener(bounded, outer))
	if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
		return nil
	}
	return errors.New("relay listener stopped unexpectedly")
}

// Count pre-auth TLS handshakes as well as already upgraded connections.
type boundedListener struct {
	net.Listener
	slots chan struct{}
}

func (l *boundedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.slots <- struct{}{}:
			return &countedConn{c, sync.OnceFunc(func() { <-l.slots })}, nil
		default:
			_ = c.Close()
		}
	}
}

type countedConn struct {
	net.Conn
	release func()
}

func (c *countedConn) Close() error {
	defer c.release()
	return c.Conn.Close()
}
