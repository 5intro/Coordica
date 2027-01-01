// Package selfupdate verifies release identity and bytes before any activation.
// It does not grant authority to stop a running project or replace a binary.
package selfupdate

import (
	"bytes"
	"context"
	"coordica/internal/networkconfig"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"coordica/internal/localfile"
)

const Repository = "5intro/Coordica"
const manifestName = "coordica-update-v1.json"
const releaseRoot = "https://github.com/" + Repository + "/releases/"
const maxManifest = 64 << 10
const maxArtifact int64 = 128 << 20

var (
	revisionRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digestRE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	tagRE      = regexp.MustCompile(`^v[0-9A-Za-z][0-9A-Za-z._-]{0,79}$`)
)

// releaseTag is set only for a maintainer-built release; source builds show the commit.
var releaseTag string

type Build struct {
	Tag      string    `json:"tag,omitempty"`
	Commit   string    `json:"commit"`
	Time     time.Time `json:"time"`
	Platform string    `json:"platform"`
	Clean    bool      `json:"clean"`
}
type Artifact struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}
type Manifest struct {
	Format     int        `json:"format"`
	Repository string     `json:"repository"`
	Tag        string     `json:"tag"`
	Commit     string     `json:"commit"`
	CommitTime time.Time  `json:"commit_time"`
	Expires    time.Time  `json:"expires"`
	APIVersion string     `json:"api_version"`
	Artifacts  []Artifact `json:"artifacts"`
}
type envelope struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func CurrentBuild() Build {
	b := Build{Platform: runtime.GOOS + "-" + runtime.GOARCH}
	if tagRE.MatchString(releaseTag) {
		b.Tag = releaseTag
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return b
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			b.Commit = s.Value
		case "vcs.time":
			b.Time, _ = time.Parse(time.RFC3339, s.Value)
		case "vcs.modified":
			b.Clean = s.Value == "false"
		}
	}
	b.Clean = b.Clean && revisionRE.MatchString(b.Commit) && !b.Time.IsZero()
	return b
}
func ArtifactName(platform string) string {
	switch platform {
	case "linux-amd64", "darwin-arm64":
		return "coordica-update-" + platform
	case "windows-amd64":
		return "coordica-update-" + platform + ".exe"
	}
	return ""
}
func strict(raw []byte, value any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
func Verify(raw []byte, key ed25519.PublicKey, now time.Time) (Manifest, error) {
	var m Manifest
	if len(key) != ed25519.PublicKeySize {
		return m, errors.New("trusted release key is not configured")
	}
	if len(raw) == 0 || len(raw) > maxManifest {
		return m, ErrReleaseMetadata
	}
	var e envelope
	if strict(raw, &e) != nil {
		return m, ErrReleaseMetadata
	}
	payload, pErr := base64.StdEncoding.Strict().DecodeString(e.Payload)
	sig, sErr := base64.StdEncoding.Strict().DecodeString(e.Signature)
	if pErr != nil || sErr != nil || !ed25519.Verify(key, payload, sig) {
		return m, ErrReleaseSignature
	}
	if strict(payload, &m) != nil || m.validate(now) != nil {
		return Manifest{}, ErrReleaseMetadata
	}
	return m, nil
}
func (m Manifest) validate(now time.Time) error {
	if m.Format != 1 || m.Repository != Repository || !tagRE.MatchString(m.Tag) || !revisionRE.MatchString(m.Commit) || m.APIVersion == "" {
		return errors.New("release identity invalid")
	}
	if m.CommitTime.IsZero() || m.CommitTime.After(now.Add(5*time.Minute)) || !m.Expires.After(now) || m.Expires.After(now.Add(366*24*time.Hour)) {
		return errors.New("release time invalid")
	}
	if len(m.Artifacts) == 0 || len(m.Artifacts) > 3 {
		return errors.New("release artifacts invalid")
	}
	seen := map[string]bool{}
	for _, a := range m.Artifacts {
		name := ArtifactName(a.Platform)
		if name == "" || seen[a.Platform] || a.Name != name || a.Size <= 0 || a.Size > maxArtifact || !digestRE.MatchString(a.SHA256) {
			return errors.New("artifact identity invalid")
		}
		seen[a.Platform] = true
	}
	return nil
}
func Select(m Manifest, b Build, apiVersion string) (Artifact, bool, error) {
	if !b.Clean || !revisionRE.MatchString(b.Commit) || b.Time.IsZero() {
		return Artifact{}, false, errors.New("current build identity is unverifiable")
	}
	if ArtifactName(b.Platform) == "" {
		return Artifact{}, false, errors.New("current build platform is unsupported")
	}
	var artifact Artifact
	for _, a := range m.Artifacts {
		if a.Platform == b.Platform {
			artifact = a
			break
		}
	}
	if artifact.Name == "" {
		return Artifact{}, false, ErrPlatformUnpublished
	}
	if m.Commit == b.Commit || !m.CommitTime.After(b.Time) {
		return Artifact{}, false, nil
	}
	if m.APIVersion != apiVersion {
		return Artifact{}, false, errors.New("release protocol requires coordinated upgrade")
	}
	return artifact, true, nil
}
func releaseURL(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "github.com":
		return strings.HasPrefix(u.Path, "/"+Repository+"/releases/")
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return true
	}
	return false
}
func Client() *http.Client {
	transport := http.DefaultTransport
	if original, ok := transport.(*http.Transport); ok {
		copy := original.Clone()
		copy.Proxy = func(r *http.Request) (*url.URL, error) {
			profile, err := networkconfig.ResolveLocal(networkconfig.Update)
			if err != nil {
				return nil, err
			}
			return networkconfig.HTTPProxy(profile)(r)
		}
		transport = copy
	}
	return &http.Client{Transport: transport, Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !releaseURL(req.URL) {
			return errors.New("untrusted release redirect")
		}
		return nil
	}}
}
func request(ctx context.Context, client *http.Client, rawURL string) (*http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil || !releaseURL(u) {
		return nil, errors.New("untrusted release URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/octet-stream")
	return client.Do(req)
}

var (
	ErrPlatformUnpublished = errors.New("latest signed release has no artifact for current platform")
	ErrUnpublished         = errors.New("signed release manifest is not published")
	ErrReleaseSignature    = errors.New("release signature verification failed")
	ErrReleaseMetadata     = errors.New("invalid or expired release metadata")
)

func Check(ctx context.Context, client *http.Client, key ed25519.PublicKey, now time.Time) (Manifest, []byte, error) {
	if len(key) != ed25519.PublicKeySize {
		return Manifest{}, nil, errors.New("trusted release key is not configured")
	}
	r, err := request(ctx, client, releaseRoot+"latest/download/"+manifestName)
	if err != nil {
		return Manifest{}, nil, err
	}
	defer r.Body.Close()
	if r.StatusCode == 404 {
		return Manifest{}, nil, ErrUnpublished
	}
	if r.StatusCode != 200 {
		return Manifest{}, nil, fmt.Errorf("release metadata HTTP %d", r.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxManifest+1))
	if err != nil {
		return Manifest{}, nil, err
	}
	m, err := Verify(raw, key, now)
	if err != nil {
		return Manifest{}, nil, err
	}
	return m, raw, nil
}
func verifyArtifact(r io.Reader, w io.Writer, a Artifact) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r, a.Size+1))
	if err != nil {
		return err
	}
	if n != a.Size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return errors.New("artifact size or digest does not match signed manifest")
	}
	return nil
}

// Stage re-verifies the offer at the moment of download; it never installs or
// runs an artifact. The caller chooses a dedicated private local directory.
func Stage(ctx context.Context, client *http.Client, raw []byte, key ed25519.PublicKey, now time.Time, current Build, apiVersion, dir string) (string, error) {
	m, err := Verify(raw, key, now)
	if err != nil {
		return "", err
	}
	a, available, err := Select(m, current, apiVersion)
	if err != nil {
		return "", err
	}
	if !available {
		return "", errors.New("no newer signed release")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("invalid staging directory")
	}
	if err = localfile.Protect(dir); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "coordica-update-*.partial")
	if err != nil {
		return "", err
	}
	name := file.Name()
	defer func() { _ = file.Close(); _ = os.Remove(name) }()
	if err = localfile.Protect(name); err != nil {
		return "", err
	}
	r, err := request(ctx, client, releaseRoot+"download/"+m.Tag+"/"+a.Name)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return "", fmt.Errorf("release artifact HTTP %d", r.StatusCode)
	}
	if err = verifyArtifact(r.Body, file, a); err != nil {
		return "", err
	}
	if err = file.Sync(); err != nil {
		return "", err
	}
	if err = file.Close(); err != nil {
		return "", err
	}
	final := strings.TrimSuffix(name, ".partial") + filepath.Ext(a.Name) + ".verified"
	if err = os.Link(name, final); err != nil {
		return "", err
	}
	return final, nil
}
