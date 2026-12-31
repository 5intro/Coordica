package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"coordica/internal/centerhost"
	"coordica/internal/localhttp"
	"coordica/internal/relay"
	"coordica/internal/selfupdate"
)

func relayConfigFlag(f *flag.FlagSet) *string {
	var path string
	f.Func("relay-config", "Local outbound relay client configuration (no direct Runner connection)", func(value string) error {
		if path != "" || strings.TrimSpace(value) == "" {
			return errors.New("specify one non-empty relay configuration path")
		}
		absolute, err := pairingCAPath(value)
		if err != nil || filepath.Clean(absolute) != absolute {
			return errors.New("cannot safely resolve the local relay configuration path")
		}
		path = absolute
		return nil
	})
	return &path
}

type centerRoute struct {
	runner, console string
	shared          bool
	via             *relay.ClientConfig
	advertised      string
	cert, key       string
	autoTLS         bool
	pair            tls.Certificate
	serverTLS       *tls.Config
}

func supplied(f *flag.FlagSet, names ...string) bool {
	found := false
	f.Visit(func(option *flag.Flag) {
		for _, name := range names {
			if option.Name == name {
				found = true
			}
		}
	})
	return found
}

// Select exactly one network surface before bootstrapping the Center. The
// relay never has a local Runner listener or a shared console handler.
func (route *centerRoute) configure(f *flag.FlagSet, file, data string, secrets []string) error {
	var err error
	if file == "" {
		route.runner, route.console, route.shared, err = centerAddresses(route.runner, route.console, route.cert, route.key)
		if err != nil {
			return err
		}
	} else {
		if supplied(f, "listen") {
			return errors.New("--relay-config and --listen are mutually exclusive; use --console-listen for the local console")
		}
		route.runner = ""
		if route.console, err = localhttp.Address(route.console); err != nil {
			return err
		}
		if !supplied(f, "runner-url", "tls-cert", "tls-key") {
			route.autoTLS = true
			route.advertised = "https://center.coordica.invalid"
			route.cert = filepath.Join(data, "relay-tls", "center.crt")
			route.key = filepath.Join(data, "relay-tls", "center.key")
		} else if route.advertised == "" || route.cert == "" || route.key == "" {
			return errors.New("custom relay identity requires --runner-url, --tls-cert and --tls-key together")
		}
		cfg, err := relay.LoadClient(file)
		if err != nil {
			return err
		}
		if err = cfg.ValidateCenter(); err != nil {
			return err
		}
		if err = centerhost.ValidateCredentialPaths(data, cfg.PrivatePaths(), route.cert, route.key); err != nil {
			return err
		}
		route.via = &cfg
	}
	protected := []string{route.cert, route.key}
	if route.via != nil {
		protected = append(protected, route.via.PrivatePaths()...)
	}
	return centerhost.ValidateCredentialPaths(data, secrets, protected...)
}

// Only the first start in a new directory may mint a new inner identity.
// Hold center.lock during creation. Never rotate a paired Center implicitly.
func (route *centerRoute) loadTLS(data string) error {
	if route.cert == "" {
		return nil
	}
	if route.autoTLS {
		dir := filepath.Dir(route.cert)
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			if _, err := os.Lstat(filepath.Join(data, "coordica.db")); !os.IsNotExist(err) {
				return errors.New("missing relay TLS identity for existing Center; restore it or explicitly configure the original certificate and key")
			}
			if err := certificate([]string{"--out", dir, "--hosts", "center.coordica.invalid"}); err != nil {
				return err
			}
		}
	}
	pair, err := tls.LoadX509KeyPair(route.cert, route.key)
	if err != nil {
		return err
	}
	route.pair = pair
	if route.via != nil {
		if _, err = centerConnectionInfo("", route.console, route.advertised, data, pair); err != nil {
			return err
		}
		origin, _ := url.Parse(route.advertised) // verified against the actual certificate above
		route.serverTLS = &tls.Config{MinVersion: tls.VersionTLS13, ServerName: origin.Hostname(), Certificates: []tls.Certificate{pair}}
	}
	return nil
}

// Re-read the actual runtime config before any update stop handoff. This
// performs the same certificate/private-inline-file checks as startup without
// touching permissions or connecting to the relay.
func updateRelayPreflight(path string, center bool) error {
	cfg, err := relay.LoadClient(path)
	if err != nil {
		return selfupdate.ErrRelayPreflight
	}
	if center && cfg.ValidateCenter() != nil {
		return selfupdate.ErrRelayPreflight
	}
	if !center && cfg.ValidateCenter() == nil {
		return selfupdate.ErrRelayPreflight
	}
	return nil
}
