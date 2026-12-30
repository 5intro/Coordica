package relay

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"coordica/internal/filelock"
	"coordica/internal/localfile"
)

// Each self-signed leaf is trusted explicitly by the other end. No party
// needs an issuing key. These identities never authenticate a Runner to the
// Center: that still requires the separate Center TLS and node enrollment.
func accessIdentity(host string) (inlinePEM, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return inlinePEM{}, "", err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return inlinePEM{}, "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return inlinePEM{}, "", err
	}
	now := time.Now()
	leaf := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Coordica relay " + serial.Text(16)},
		NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if host != "" {
		leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		if ip := net.ParseIP(host); ip != nil {
			leaf.IPAddresses = []net.IP{ip}
		} else {
			leaf.DNSNames = []string{host}
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		return inlinePEM{}, "", err
	}
	sum := sha256.Sum256(der)
	return inlinePEM{
		Leaf:   string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		Secret: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})),
	}, hex.EncodeToString(sum[:]), nil
}

func setupAddress(host string, port int) (string, error) {
	bad := errors.New("relay setup needs a single IP or DNS name and valid port")
	if port <= 0 || port > 65535 || len(host) > 253 {
		return "", bad
	}
	bind := "0.0.0.0"
	if address, err := netip.ParseAddr(host); err == nil {
		if address.Zone() != "" || address.IsUnspecified() || address.IsMulticast() || address.Is4In6() {
			return "", bad
		}
		if address.Is6() {
			bind = "::"
		}
		if address.IsLoopback() {
			bind = address.String()
		}
	} else {
		if strings.Trim(host, ".0123456789") == "" {
			return "", bad
		}
		label := regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")
		for _, s := range strings.Split(host, ".") {
			if !label.MatchString(s) {
				return "", bad
			}
		}
		if strings.EqualFold(host, "localhost") {
			bind = "127.0.0.1"
		}
	}
	return net.JoinHostPort(bind, strconv.Itoa(port)), nil
}

func encodeConfig(v any) ([]byte, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil || len(raw)+1 > 64<<10 {
		return nil, errors.New("invalid or oversized relay configuration")
	}
	return append(raw, '\n'), nil
}

func writeConfig(file string, v any) error {
	raw, err := encodeConfig(v)
	if err != nil {
		return err
	}
	return localfile.WritePrivate(file, raw)
}

func (s *serverFile) issue(dir, host, role string, first bool) (string, error) {
	leaf, pin, err := accessIdentity("")
	if err != nil {
		return "", err
	}
	s.Roots += leaf.Leaf
	leaf.Roots = s.Leaf
	name := role + ".json"
	if role == centerRole {
		s.Tenants[0].Center = pin
	} else {
		s.Tenants[0].Runners = append(s.Tenants[0].Runners, pin)
		if !first {
			name = "runner-" + pin[:12] + ".json"
		}
	}
	file := filepath.Join(dir, name)
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		return "", errors.New("refusing to overwrite relay access file")
	}
	_, port, err := net.SplitHostPort(s.Listen)
	if err != nil {
		return "", errors.New("invalid relay listen address")
	}
	// A client file is useless if its pin cannot fit in the server record.
	if _, err := encodeConfig(s); err != nil {
		return "", err
	}
	v := clientFile{Role: role, URL: "wss://" + net.JoinHostPort(host, port), inlinePEM: leaf}
	return name, writeConfig(file, v)
}

// Initialize creates a new private directory. Install server.json last, so
// an interrupted setup cannot serve a partially provisioned relay.
func Initialize(dir, host string, port int) error {
	bind, err := setupAddress(host, port)
	if err != nil {
		return err
	}
	identity, _, err := accessIdentity(host)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return errors.New("need a new writable relay directory; existing setup preserved")
	}
	if err := localfile.Protect(dir); err != nil {
		return err
	}
	s := serverFile{Listen: bind, inlinePEM: identity, Tenants: []tenant{{ID: "team"}}}
	for _, role := range []string{centerRole, runnerRole} {
		if _, err := s.issue(dir, host, role, true); err != nil {
			return err
		}
	}
	return writeConfig(filepath.Join(dir, "server.json"), s)
}

// Quick setup pins self-signed, single-purpose leaves. Do not treat an
// operator-supplied CA or certificate chain as a set of removable identities.
func quickLeaf(c *x509.Certificate, usage x509.ExtKeyUsage) bool {
	return !c.IsCA && c.BasicConstraintsValid && c.KeyUsage == x509.KeyUsageDigitalSignature &&
		len(c.ExtKeyUsage) == 1 && c.ExtKeyUsage[0] == usage && len(c.UnknownExtKeyUsage) == 0 &&
		c.SignatureAlgorithm == x509.ECDSAWithSHA256 &&
		c.Subject.CommonName == "Coordica relay "+c.SerialNumber.Text(16) && bytes.Equal(c.RawIssuer, c.RawSubject) &&
		c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
}

func (s *serverFile) retainEnrolled(members map[[32]byte]*member) error {
	invalid := errors.New("need the original quick setup certificates for every registered identity")
	var kept bytes.Buffer
	seen := make(map[[32]byte]bool)
	for rest := []byte(s.Roots); len(rest) > 0; {
		block, tail := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 ||
			!bytes.Equal(rest[:len(rest)-len(tail)], pem.EncodeToMemory(block)) {
			return invalid
		}
		leaf, err := x509.ParseCertificate(block.Bytes)
		pin := sha256.Sum256(block.Bytes)
		if err != nil || !quickLeaf(leaf, x509.ExtKeyUsageClientAuth) || seen[pin] {
			return invalid
		}
		if members[pin] != nil {
			kept.Write(rest[:len(rest)-len(tail)])
			seen[pin] = true
		}
		rest = tail
	}
	if len(seen) != len(members) {
		return invalid
	}
	s.Roots = kept.String()
	return nil
}

// AddRunner only changes one locally initialized relay. The next server
// start activates the new pin. Lost access files are never reconstructed.
func AddRunner(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("missing setup directory")
	}
	release, err := filelock.Acquire(filepath.Join(dir, ".issuance.lock"))
	if err != nil {
		return "", errors.New("cannot lock relay setup")
	}
	defer release()
	var s serverFile
	config, err := readConfig(filepath.Join(dir, "server.json"), &s)
	if err != nil {
		return "", err
	}
	if len(s.Tenants) != 1 || s.Tenants[0].ID != "team" || s.Leaf == "" || len(s.Tenants[0].Runners) >= 32 {
		return "", errors.New("need an initialized relay with fewer than 32 Runner identities")
	}
	members, err := enroll(s.Tenants)
	if err != nil {
		return "", err
	}
	_, pair, err := s.identity(config, s.ClientCA, s.Cert, s.Key, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return "", err
	}
	leaf := pair.Leaf
	if !quickLeaf(leaf, x509.ExtKeyUsageServerAuth) ||
		s.Leaf != string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})) {
		return "", errors.New("need the original quick setup server identity")
	}
	if err := s.retainEnrolled(members); err != nil {
		return "", err
	}
	var host string
	switch {
	case len(leaf.IPAddresses) == 1 && len(leaf.DNSNames) == 0:
		host = leaf.IPAddresses[0].String()
	case len(leaf.DNSNames) == 1 && len(leaf.IPAddresses) == 0:
		host = leaf.DNSNames[0]
	default:
		return "", errors.New("need a single fixed relay host")
	}
	name, err := s.issue(dir, host, runnerRole, false)
	if err != nil {
		return "", err
	}
	if err = writeConfig(config, s); err != nil {
		return "", err
	}
	return name, nil
}
