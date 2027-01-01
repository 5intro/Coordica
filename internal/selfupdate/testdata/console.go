// Copied only into a disposable fixture commit of cmd/coordica. The supervisor,
// application entry point, update client and all admission checks remain real.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/localfile"
	"coordica/internal/selfupdate"
)

func fixtureContext(parent context.Context) context.Context {
	// The static compatibility command does not access the fixture's network,
	// data, or trust configuration. It is deliberately given none.
	if len(os.Args) == 2 && os.Args[1] == "update-compatibility" {
		return parent
	}

	// Map only the release host to the test's loopback HTTPS listener.
	// The explicit test root is process-local. No system trust changes.
	der, err := base64.StdEncoding.DecodeString(os.Getenv("FIXTURE_CERT"))
	if err != nil {
		panic(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		panic(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	http.DefaultTransport = &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS13},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address == "github.com:443" {
				address = os.Getenv("FIXTURE_RELEASE")
			}
			if host, _, err := net.SplitHostPort(address); err != nil || host != "127.0.0.1" {
				return nil, errors.New("fixture accepts loopback only")
			}
			return new(net.Dialer).DialContext(ctx, network, address)
		},
	}
	// Reproduce a stopped startup failure *after* touching data, before
	// readiness. Leave the failed copy distinguishable from both backups.
	if _, err := os.Stat("fail-" + selfupdate.CurrentBuild().Tag); err == nil {
		if err := localfile.WritePrivate(filepath.Join(os.Args[3], "probe"), []byte("failed")); err != nil {
			panic(err)
		}
		os.Exit(9)
	}
	// Portable equivalent of a foreground Ctrl+C for test teardown.
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	go func() {
		defer cancel()
		for ctx.Err() == nil {
			if _, err := os.Stat("stop"); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	return ctx
}
