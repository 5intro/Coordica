package relay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fixture struct {
	relayURL string
	roots    *x509.CertPool
	inner    tls.Certificate
	clients  []ClientConfig
	stop     context.CancelFunc
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func issue(t *testing.T, name string, usage x509.ExtKeyUsage, parent *tls.Certificate) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(t, err)
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	check(t, err)
	template := &x509.Certificate{
		Subject: pkix.Name{CommonName: name}, SerialNumber: n,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
	}
	if parent == nil {
		template.IsCA = true
		template.KeyUsage = x509.KeyUsageCertSign
		parent = &tls.Certificate{Leaf: template, PrivateKey: key}
	} else {
		template.ExtKeyUsage = []x509.ExtKeyUsage{usage}
		template.DNSNames = []string{name}
		if name == "relay.test" {
			template.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, parent.Leaf, &key.PublicKey, parent.PrivateKey)
	check(t, err)
	leaf, err := x509.ParseCertificate(raw)
	check(t, err)
	return tls.Certificate{Certificate: [][]byte{raw}, Leaf: leaf, PrivateKey: key}
}

func trust(cert tls.Certificate) *x509.CertPool {
	roots := x509.NewCertPool()
	roots.AddCert(cert.Leaf)
	return roots
}

func config(t *testing.T, role, url string, ca, cert tls.Certificate) ClientConfig {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, body []byte) { check(t, os.WriteFile(filepath.Join(dir, name), body, 0600)) }
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	check(t, err)
	write("identity.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	write("identity.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Leaf.Raw}))
	write("issuer.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Leaf.Raw}))
	raw, err := json.Marshal(clientFile{Role: role, URL: url, CA: "issuer.crt", Cert: "identity.crt", Key: "identity.key"})
	check(t, err)
	write("client.json", raw)
	cfg, err := LoadClient(filepath.Join(dir, "client.json"))
	check(t, err)
	return cfg
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	outerCA := issue(t, "outer", 0, nil)
	clientCA := issue(t, "clients", 0, nil)
	innerCA := issue(t, "inner", 0, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	f := &fixture{
		relayURL: "wss://" + ln.Addr().String(), roots: trust(innerCA),
		inner: issue(t, "center.invalid", x509.ExtKeyUsageServerAuth, &innerCA),
	}
	var pins []string
	for i, role := range []string{centerRole, runnerRole, centerRole, runnerRole, runnerRole} {
		cert := issue(t, fmt.Sprintf("peer-%d", i), x509.ExtKeyUsageClientAuth, &clientCA)
		f.clients = append(f.clients, config(t, role, f.relayURL, outerCA, cert))
		pins = append(pins, fmt.Sprintf("%x", sha256.Sum256(cert.Leaf.Raw)))
	}
	members, err := enroll([]tenant{{"one", pins[0], pins[1:2]}, {"two", pins[2], pins[3:4]}})
	check(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	f.stop = cancel
	outer := issue(t, "relay.test", x509.ExtKeyUsageServerAuth, &outerCA)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, trust(clientCA), outer, members) }()
	t.Cleanup(func() { cancel(); check(t, <-done) })
	return f
}

func (f *fixture) center(t *testing.T, i int, h http.HandlerFunc) context.CancelFunc {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	cfg := &tls.Config{ServerName: "center.invalid", Certificates: []tls.Certificate{f.inner}}
	go func() { done <- ServeCenter(ctx, f.clients[i], cfg, h) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			check(t, err)
		case <-time.After(10 * time.Second):
			t.Error("Center did not shut down")
		}
	})
	return stop
}

const serviceURL = "https://center.invalid:8443"

func (f *fixture) runner(t *testing.T, i int) *http.Client {
	t.Helper()
	rt, err := f.clients[i].RoundTripper(serviceURL, &tls.Config{RootCAs: f.roots})
	check(t, err)
	return &http.Client{Transport: rt, Timeout: 8 * time.Second}
}
