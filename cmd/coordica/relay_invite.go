package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"flag"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"coordica/internal/jsoninput"
)

// The console exports only the public inner identity and a short-lived
// application pairing. Outer mTLS material stays on each enrolled host.
type relayInvitation struct {
	Version        string    `json:"version"`
	Transport      string    `json:"runner_transport"`
	CenterURL      string    `json:"center_url"`
	CertificatePEM string    `json:"ca_certificate_pem"`
	CertificateSHA string    `json:"ca_sha256"`
	Code           string    `json:"pairing_code"`
	ExpiresAt      time.Time `json:"expires_at"`
	Name           string    `json:"name"`
}

func readRelayInvitation(f *flag.FlagSet, relayFile, path string) (relayInvitation, error) {
	var invite relayInvitation
	if relayFile == "" || path == "" || supplied(f, "name", "center", "ca", "code-file", "profile") {
		return invite, errors.New("--invite-file requires --relay-config and replaces --name, --center, --ca, --profile and --code-file")
	}
	src := os.Stdin
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return invite, errors.New("cannot open relay invitation")
		}
		defer file.Close()
		src = file
	}
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil || len(raw) > limit || jsoninput.Decode(raw, &invite, limit) != nil ||
		invite.Transport != "relay" || invite.Version != version || strings.TrimSpace(invite.Name) == "" ||
		!strings.HasPrefix(invite.Code, "pair_") || !time.Now().Before(invite.ExpiresAt) {
		return relayInvitation{}, errors.New("invalid, incompatible or expired relay invitation")
	}
	// Pin only the leaf whose DER fingerprint the Owner supplied. Never
	// import additional roots from an invitation, even for a chained cert.
	block, rest := pem.Decode([]byte(invite.CertificatePEM))
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || strings.Contains(invite.CertificatePEM, "PRIVATE KEY") {
		return relayInvitation{}, errors.New("invalid relay invitation certificate")
	}
	for len(bytes.TrimSpace(rest)) > 0 {
		var next *pem.Block
		next, rest = pem.Decode(rest)
		if next == nil || next.Type != "CERTIFICATE" || len(next.Headers) != 0 {
			return relayInvitation{}, errors.New("invalid relay invitation certificate chain")
		}
	}
	digest := sha256.Sum256(block.Bytes)
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil || hex.EncodeToString(digest[:]) != invite.CertificateSHA {
		return relayInvitation{}, errors.New("relay invitation certificate fingerprint mismatch")
	}
	origin, err := url.Parse(invite.CenterURL)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || leaf.VerifyHostname(origin.Hostname()) != nil {
		return relayInvitation{}, errors.New("relay invitation does not identify the stated Center")
	}
	invite.CertificatePEM = string(pem.EncodeToMemory(block))
	return invite, nil
}
