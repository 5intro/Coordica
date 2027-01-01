package networkconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"coordica/internal/jsoninput"
	"coordica/internal/localfile"
)

type Profile struct {
	Mode    string `json:"mode"`
	Origin  string `json:"origin,omitempty"`
	NoProxy string `json:"no_proxy,omitempty"`
}
type Settings struct {
	Profiles map[Component]Profile `json:"profiles"`
}
type ProfileView struct {
	Component  Component `json:"component"`
	Saved      Profile   `json:"saved"`
	ActiveMode string    `json:"active_mode"`
	Source     string    `json:"source"`
	Configured bool      `json:"configured"`
	Valid      bool      `json:"valid"`
}
type Status struct {
	Revision        string        `json:"revision"`
	RestartRequired bool          `json:"restart_required"`
	Profiles        []ProfileView `json:"profiles"`
}
type SaveRequest struct {
	ExpectedRevision string   `json:"expected_revision"`
	Settings         Settings `json:"settings"`
}

var ErrRevision = errors.New("network configuration revision changed")
var ErrProfile = errors.New("invalid component network configuration")

var activeSettings struct {
	sync.RWMutex
	value Settings
}

type Manager struct {
	mu            sync.Mutex
	path          string
	active, saved Settings
	SandboxProbe  func(context.Context) ProbeResult
	lastProbe     map[Component]time.Time
}

func settingsRevision(s Settings) string {
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validateSettings(s Settings) error {
	if s.Profiles == nil || len(s.Profiles) > 4 {
		return ErrProfile
	}
	for c, p := range s.Profiles {
		if c != Update && c != Git && c != Model && c != Sandbox {
			return ErrProfile
		}
		if p.Mode != "inherit" && p.Mode != "custom" && p.Mode != "direct" {
			return ErrProfile
		}
		if len(p.Origin) > 2048 || len(p.NoProxy) > 2048 || strings.ContainsAny(p.Origin+p.NoProxy, "\x00\r\n") {
			return ErrProfile
		}
		if p.Mode != "custom" && (p.Origin != "" || p.NoProxy != "") {
			return ErrProfile
		}
		if p.Mode == "custom" {
			if !ValidBypassList(p.NoProxy) {
				return ErrProfile
			}
			u, err := url.Parse(p.Origin)
			if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.Path != "" && u.Path != "/" || u.Scheme != "http" && u.Scheme != "https" {
				return ErrProfile
			}
		}
	}
	return nil
}

func LoadSettings(dir string) (*Manager, error) {
	path := filepath.Join(dir, "network-profiles.json")
	b, err := os.ReadFile(path)
	s := Settings{Profiles: map[Component]Profile{}}
	if err == nil {
		if jsoninput.Decode(b, &s, 32<<10) != nil || validateSettings(s) != nil {
			return nil, ErrProfile
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("cannot read local network configuration")
	}
	m := &Manager{path: path, active: s, saved: s}
	activeSettings.Lock()
	activeSettings.value = s
	activeSettings.Unlock()
	return m, nil
}

// Saved settings are activated only on manual/supervised restart. This avoids
// changing the network context of an existing Run, update or Git publication.
func (m *Manager) Save(in SaveRequest) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if in.ExpectedRevision != settingsRevision(m.saved) {
		return m.statusLocked(), ErrRevision
	}
	if err := validateSettings(in.Settings); err != nil {
		return m.statusLocked(), err
	}
	b, err := json.MarshalIndent(in.Settings, "", "  ")
	if err != nil {
		return m.statusLocked(), ErrProfile
	}
	if err = localfile.WritePrivate(m.path, b); err != nil {
		return m.statusLocked(), errors.New("cannot save local network configuration")
	}
	m.saved = in.Settings
	return m.statusLocked(), nil
}
func (m *Manager) Status() Status { m.mu.Lock(); defer m.mu.Unlock(); return m.statusLocked() }
func (m *Manager) statusLocked() Status {
	status := Status{Revision: settingsRevision(m.saved), RestartRequired: settingsRevision(m.saved) != settingsRevision(m.active)}
	ambient := resolveMap(os.Environ())
	for _, c := range []Component{Update, Git, Model, Sandbox} {
		p := m.saved.Profiles[c]
		if p.Mode == "" {
			p.Mode = "inherit"
		}
		ap := m.active.Profiles[c]
		if ap.Mode == "" {
			ap.Mode = "inherit"
		}
		source := "ambient"
		legacy.RLock()
		if legacy.shared != "" && ap.Mode == "inherit" {
			source = "legacy_shared"
		}
		legacy.RUnlock()
		if _, ok := m.active.Profiles[c]; ok {
			source = "saved"
		}
		prefix := "COORDICA_" + string(c) + "_"
		for _, key := range append([]string{"PROXY_MODE"}, proxyKeys...) {
			if _, ok := ambient[prefix+key]; ok {
				source = "environment"
			}
		}
		mode := ap.Mode
		if v := ambient[prefix+"PROXY_MODE"]; v != "" {
			mode = v
		}
		profile, err := ResolveLocal(c)
		status.Profiles = append(status.Profiles, ProfileView{Component: c, Saved: p, ActiveMode: mode, Source: source, Configured: profile["HTTPS_PROXY"] != "" || profile["HTTP_PROXY"] != "" || profile["ALL_PROXY"] != "", Valid: err == nil})
	}
	return status
}

func savedEnvironment(s Settings, c Component) []string {
	p, ok := s.Profiles[c]
	if !ok {
		return nil
	}
	prefix := "COORDICA_" + string(c) + "_"
	out := []string{prefix + "PROXY_MODE=" + p.Mode}
	if p.Mode == "custom" {
		out = append(out, prefix+"HTTPS_PROXY="+p.Origin, prefix+"HTTP_PROXY="+p.Origin, prefix+"NO_PROXY="+p.NoProxy)
	}
	return out
}

// Reject pasted URLs, credentials, paths and free text in the publicly shown
// saved bypass list. Support ordinary host suffixes, IPs, CIDRs and ports.
func ValidBypassList(value string) bool {
	for _, raw := range strings.Split(value, ",") {
		host := strings.TrimSpace(raw)
		if host == "" || host == "*" {
			continue
		}
		if _, err := netip.ParsePrefix(host); err == nil {
			continue
		}
		if _, err := netip.ParseAddr(host); err == nil {
			continue
		}
		if h, p, err := net.SplitHostPort(host); err == nil {
			port, e := strconv.Atoi(p)
			if e != nil || port < 1 || port > 65535 {
				return false
			}
			host = h
		}
		if _, err := netip.ParseAddr(host); err == nil {
			continue
		}
		host = strings.TrimPrefix(strings.TrimPrefix(host, "*."), ".")
		if host == "" {
			return false
		}
		for _, c := range host {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}
