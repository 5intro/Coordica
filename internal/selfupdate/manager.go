package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const checkInterval = 30 * time.Minute

type Offer struct {
	ID       string   `json:"id"`
	Tag      string   `json:"tag"`
	Commit   string   `json:"commit"`
	Artifact Artifact `json:"artifact"`
}
type Status struct {
	Build     Build     `json:"build"`
	State     string    `json:"state"`
	Message   string    `json:"message"`
	CheckedAt time.Time `json:"checked_at,omitempty"`
	Offer     *Offer    `json:"offer,omitempty"`
}

// Manager owns one machine-local release check and one explicit download at a
// time. No task, remote node or browser input can select a URL or trust key.
// The activation procedure is a separate lifecycle operation, not a download.
type Manager struct {
	mu              sync.Mutex
	ctx             context.Context
	client          *http.Client
	key             ed25519.PublicKey
	build           Build
	apiVersion, dir string
	now             func() time.Time
	nextCheck       time.Time
	status          Status
	signed          []byte
	stagedPath      string
}

func NewManager(ctx context.Context, apiVersion, dir string) *Manager {
	encoded := strings.TrimSpace(os.Getenv("COORDICA_UPDATE_PUBLIC_KEY"))
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize {
		key = nil
	}
	return newManager(ctx, Client(), key, CurrentBuild(), apiVersion, dir, time.Now)
}
func newManager(ctx context.Context, client *http.Client, key ed25519.PublicKey, b Build, apiVersion, dir string, now func() time.Time) *Manager {
	m := &Manager{ctx: ctx, client: client, key: append(ed25519.PublicKey(nil), key...), build: b, apiVersion: apiVersion, dir: dir, now: now, status: Status{Build: b, State: "idle"}}
	if len(m.key) != ed25519.PublicKeySize {
		m.status.State = "unconfigured"
		m.status.Message = "尚未配置可信发布公钥，不会检查或安装更新。"
	}
	return m
}
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkLocked(false)
	return m.copyStatus()
}
func (m *Manager) Refresh() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkLocked(true)
	return m.copyStatus()
}
func (m *Manager) copyStatus() Status {
	s := m.status
	if s.Offer != nil {
		offer := *s.Offer
		s.Offer = &offer
	}
	return s
}
func (m *Manager) checkLocked(force bool) {
	if len(m.key) != ed25519.PublicKeySize || m.status.State == "checking" || m.status.State == "staging" || m.status.State == "staged" {
		return
	}
	now := m.now()
	if now.Before(m.nextCheck) && (!force || now.Sub(m.status.CheckedAt) < 15*time.Second) {
		return
	}
	m.status.State = "checking"
	m.status.Message = "正在核对官方签名发布…"
	m.status.Offer = nil
	m.signed = nil
	go m.check()
}
func (m *Manager) check() {
	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer cancel()
	now := m.now()
	manifest, raw, err := Check(ctx, m.client, m.key, now)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.CheckedAt = m.now()
	m.nextCheck = m.status.CheckedAt.Add(checkInterval)
	if err != nil {
		m.status.State = "unavailable"
		m.status.Message = "无法核实官方更新；请稍后重试。"
		if errors.Is(err, ErrUnpublished) {
			m.status.Message = "尚无已发布的签名升级清单。"
		}
		return
	}
	artifact, available, err := Select(manifest, m.build, m.apiVersion)
	if err != nil {
		m.status.State = "unavailable"
		m.status.Message = "已验证的发布不适用于当前安装或协议。"
		return
	}
	if !available {
		m.status.State = "current"
		m.status.Message = "未发现可用的较新签名发布。"
		return
	}
	digest := sha256.Sum256(raw)
	m.status.Offer = &Offer{ID: hex.EncodeToString(digest[:]), Tag: manifest.Tag, Commit: manifest.Commit, Artifact: artifact}
	m.signed = append([]byte(nil), raw...)
	m.status.State = "available"
	m.status.Message = "发现已验证的新版本。"
}

// StartStage accepts only the offer the local user actually inspected. A lost
// HTTP response cannot start the same operation again or mislabel it installed.
func (m *Manager) StartStage(id string) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.Offer == nil || id != m.status.Offer.ID {
		return m.copyStatus(), errors.New("update offer changed; check again")
	}
	switch m.status.State {
	case "staging", "staged":
		return m.copyStatus(), nil
	case "available":
	default:
		return m.copyStatus(), errors.New("update is not available")
	}
	raw := append([]byte(nil), m.signed...)
	m.status.State = "staging"
	m.status.Message = "正在下载并核验制品…"
	go m.stage(raw)
	return m.copyStatus(), nil
}
func (m *Manager) stage(raw []byte) {
	ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
	defer cancel()
	path, err := Stage(ctx, m.client, raw, m.key, m.now(), m.build, m.apiVersion, m.dir)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.status.State = "unavailable"
		m.status.Message = "下载或核验失败，未更换程序；请重新检查。"
		m.nextCheck = time.Time{}
		return
	}
	m.stagedPath = path
	m.status.State = "staged"
	m.status.Message = "新版制品已核验并暂存；尚未替换或重启程序。"
}
