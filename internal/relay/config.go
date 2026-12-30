// Package relay connects pre-enrolled Center and Runner instances. It only
// exposes the Runner HTTP transport, not a listener or arbitrary dial target.
package relay

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"coordica/internal/jsoninput"
	"coordica/internal/localfile"
)

const (
	centerRole  = "center"
	runnerRole  = "runner"
	route       = "/v1/coordica/"
	protocol    = "coordica-runner-tls-v1"
	maxFrame    = 32 << 10
	lifetime    = 2 * time.Minute
	centerSlots = 8
	runnerSlots = 4
)

type inlinePEM struct {
	Roots  string `json:"ca_pem,omitempty"`
	Leaf   string `json:"cert_pem,omitempty"`
	Secret string `json:"key_pem,omitempty"`
}

type clientFile struct {
	Role string `json:"role"`
	URL  string `json:"url"`
	CA   string `json:"ca,omitempty"`
	Cert string `json:"cert,omitempty"`
	Key  string `json:"key,omitempty"`
	inlinePEM
}

// ClientConfig keeps outer TLS identities separate from the original Center
// certificate, pairing code and node token. Re-read on a controlled restart.
type ClientConfig struct {
	role     string
	endpoint string
	outer    *tls.Config
	paths    []string
}

func readConfig(path string, v any) (string, error) {
	const limit = 64 << 10
	full, err := filepath.Abs(path)
	if err != nil || path == "" {
		return "", errors.New("invalid relay configuration path")
	}
	f, err := os.Open(full)
	if err != nil {
		return "", errors.New("cannot open relay configuration")
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(buf) > limit || jsoninput.Decode(buf, v, limit) != nil {
		return "", errors.New("invalid relay configuration JSON")
	}
	return full, nil
}

func anchored(config, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(filepath.Dir(config), path)
}

func (p inlinePEM) identity(config, ca, cert, key string, usage x509.ExtKeyUsage) (*x509.CertPool, tls.Certificate, error) {
	var pair tls.Certificate
	var data []byte
	var err error
	if p != (inlinePEM{}) {
		if ca != "" || cert != "" || key != "" || localfile.CheckPrivate(config) != nil {
			return nil, tls.Certificate{}, errors.New("use a private relay JSON file without mixed credential paths")
		}
		data = []byte(p.Roots)
		pair, err = tls.X509KeyPair([]byte(p.Leaf), []byte(p.Secret))
	} else {
		if ca == "" || cert == "" || key == "" {
			return nil, tls.Certificate{}, errors.New("missing relay certificate paths")
		}
		data, err = os.ReadFile(anchored(config, ca))
		if err == nil {
			pair, err = tls.LoadX509KeyPair(anchored(config, cert), anchored(config, key))
		}
	}
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(data) {
		return nil, tls.Certificate{}, errors.New("invalid relay certificate, key or trust roots")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	now := time.Now()
	if err != nil || leaf.IsCA || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != usage {
		return nil, tls.Certificate{}, errors.New("expected a current, dedicated relay leaf certificate with the correct extended key usage")
	}
	pair.Leaf = leaf
	return pool, pair, nil
}

func origin(raw, scheme string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != scheme || u.User != nil || u.Hostname() == "" || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#") || strings.Contains(u.Host, "%") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("invalid relay or Center origin")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, errors.New("invalid origin port")
		}
	}
	return u, nil
}

func LoadClient(path string) (ClientConfig, error) {
	var f clientFile
	config, err := readConfig(path, &f)
	if err != nil {
		return ClientConfig{}, err
	}
	u, err := origin(f.URL, "wss")
	if err != nil || (f.Role != centerRole && f.Role != runnerRole) {
		return ClientConfig{}, errors.New("expected a fixed wss relay origin and center or runner role")
	}
	roots, leaf, err := f.identity(config, f.CA, f.Cert, f.Key, x509.ExtKeyUsageClientAuth)
	if err != nil {
		return ClientConfig{}, err
	}
	paths := []string{config}
	if f.Key != "" {
		paths = append(paths, anchored(config, f.Key), anchored(config, f.Cert), anchored(config, f.CA))
	}
	return ClientConfig{
		role:     f.Role,
		endpoint: "wss://" + u.Host + route + f.Role,
		outer: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: u.Hostname(),
			Certificates: []tls.Certificate{leaf}, NextProtos: []string{"http/1.1"},
		},
		paths: paths,
	}, nil
}

func (cfg ClientConfig) PrivatePaths() []string {
	return append([]string(nil), cfg.paths...)
}

func (cfg ClientConfig) ValidateCenter() error {
	if cfg.role != centerRole || cfg.outer == nil {
		return errors.New("Center relay requires a center client configuration")
	}
	return nil
}

func address(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}
