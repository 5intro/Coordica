package selfupdate

import (
	"context"
	"coordica/internal/domain"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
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
	Build            Build                   `json:"build"`
	State            string                  `json:"state"`
	Message          string                  `json:"message"`
	CheckedAt        time.Time               `json:"checked_at,omitempty"`
	Offer            *Offer                  `json:"offer,omitempty"`
	CanActivate      bool                    `json:"can_activate,omitempty"`
	RestartConfirmed bool                    `json:"restart_confirmed,omitempty"`
	FailureCode      string                  `json:"failure_code,omitempty"`
	StagedOffer      *Offer                  `json:"staged_offer,omitempty"`
	Trust            TrustReport             `json:"trust"`
	Supervisor       SupervisorReport        `json:"supervisor"`
	Readiness        *domain.UpdateReadiness `json:"readiness,omitempty"`
}

// Manager owns one machine-local release check and one explicit download at a
// time. No task, remote node or browser input can select a URL or trust key.
// The activation procedure is a separate lifecycle operation, not a download.
type Manager struct {
	mu                 sync.Mutex
	ctx                context.Context
	client             *http.Client
	key                ed25519.PublicKey
	build              Build
	apiVersion, dir    string
	now                func() time.Time
	nextCheck          time.Time
	nextForcedCheck    time.Time
	restartObserved    chan struct{}
	status             Status
	signed             []byte
	stagedPath         string
	stagedSigned       []byte
	activate           func(string, []byte, string) error
	readiness          func(context.Context, string, bool) domain.UpdateReadiness
	compatibilityBlock *domain.UpdateIssue
	compatibilityOffer string
	handoffUnresolved  bool
}

func NewManager(ctx context.Context, apiVersion, dir string) *Manager {
	key, trust := ConfiguredTrust()
	m := newManager(ctx, Client(), key, CurrentBuild(), apiVersion, dir, time.Now)
	m.status.Trust = trust
	if len(key) != ed25519.PublicKeySize {
		m.status.FailureCode, m.status.Message = trustProblem(trust)
	}
	return m
}
func newManager(ctx context.Context, client *http.Client, key ed25519.PublicKey, b Build, apiVersion, dir string, now func() time.Time) *Manager {
	m := &Manager{ctx: ctx, client: client, key: append(ed25519.PublicKey(nil), key...), build: b, apiVersion: apiVersion, dir: dir, now: now, status: Status{Build: b, State: "idle", Trust: TrustReport{Source: "locally_provided", Fingerprint: keyFingerprint(key)}, Supervisor: SupervisorReport{State: "foreground"}}}
	if len(m.key) != ed25519.PublicKeySize {
		m.status.State = "unconfigured"
		m.status.Trust = TrustReport{Source: "missing_builtin"}
		m.status.FailureCode, m.status.Message = trustProblem(m.status.Trust)
	}
	return m
}
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkLocked(false)
	m.observeReadinessLocked()
	if m.status.RestartConfirmed && m.restartObserved != nil {
		close(m.restartObserved)
		m.restartObserved = nil
	}
	return m.copyStatus()
}
func (m *Manager) Refresh() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkLocked(true)
	m.observeReadinessLocked()
	return m.copyStatus()
}
func (m *Manager) copyStatus() Status {
	s := m.status
	if s.Supervisor.Build != nil {
		build := *s.Supervisor.Build
		s.Supervisor.Build = &build
	}
	if s.Supervisor.Trust != nil {
		trust := *s.Supervisor.Trust
		s.Supervisor.Trust = &trust
	}
	if s.StagedOffer != nil {
		copy := *s.StagedOffer
		s.StagedOffer = &copy
	}
	if s.Offer != nil {
		offer := *s.Offer
		s.Offer = &offer
	}
	if s.Readiness != nil {
		r := *s.Readiness
		r.Blockers = append([]domain.UpdateIssue{}, r.Blockers...)
		r.Notices = append([]domain.UpdateIssue{}, r.Notices...)
		s.Readiness = &r
	}
	return s
}
func (m *Manager) checkLocked(force bool) {
	if m.handoffUnresolved {
		return
	}
	if len(m.key) != ed25519.PublicKeySize || m.status.State == "checking" || m.status.State == "staging" || (m.status.State == "staged" && !force) || m.status.State == "activating" {
		return
	}
	now := m.now()
	if !force && now.Before(m.nextCheck) || force && now.Before(m.nextForcedCheck) {
		return
	}
	if force {
		m.nextForcedCheck = now.Add(15 * time.Second)
	}
	m.status.State = "checking"
	m.status.FailureCode = ""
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
		m.status.FailureCode, m.status.Message = classifyReleaseFailure(err)
		m.keepStagedLocked()
		return
	}
	artifact, available, err := Select(manifest, m.build, m.apiVersion)
	if err != nil {
		m.status.State = "unavailable"
		m.status.Message = "已验证的发布不适用于当前安装或协议。"
		m.status.FailureCode = "incompatible"
		if errors.Is(err, ErrPlatformUnpublished) {
			m.status.FailureCode = "platform_unpublished"
			m.status.Message = "官方签名更新渠道暂未发布本平台制品；保留当前安装，等待本平台发布。"
		}
		m.keepStagedLocked()
		return
	}
	if !available {
		m.status.State = "current"
		m.status.Message = "未发现可用的较新签名发布。"
		m.keepStagedLocked()
		return
	}
	digest := sha256.Sum256(raw)
	m.status.Offer = &Offer{ID: hex.EncodeToString(digest[:]), Tag: manifest.Tag, Commit: manifest.Commit, Artifact: artifact}
	if m.status.StagedOffer != nil && m.status.StagedOffer.ID == m.status.Offer.ID {
		m.keepStagedLocked()
		m.status.Message = "已暂存当前最新签名版本；尚未安装或重启。"
		return
	}
	m.signed = append([]byte(nil), raw...)
	m.status.State = "available"
	m.status.Message = "发现已验证的新版本。"
	if m.status.StagedOffer != nil {
		m.status.Message = "发现已验证的新版本；原暂存制品仍保留，下载并核验成功后才替换。"
	}
}

func (m *Manager) keepStagedLocked() {
	if m.status.StagedOffer == nil {
		return
	}
	m.status.State = "staged"
	copy := *m.status.StagedOffer
	m.status.Offer = &copy
	m.signed = append([]byte(nil), m.stagedSigned...)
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
	case "staging", "activating":
		return m.copyStatus(), nil
	case "staged":
		return m.copyStatus(), nil
	case "available":
	default:
		return m.copyStatus(), errors.New("update is not available")
	}
	if err := m.requireReadinessLocked("download"); err != nil {
		return m.copyStatus(), err
	}
	raw := append([]byte(nil), m.signed...)
	m.status.State = "staging"
	m.status.FailureCode = ""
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
		m.status.FailureCode, _ = classifyReleaseFailure(err)
		m.status.Offer = nil
		m.signed = nil
		m.keepStagedLocked()
		// Preserve the failure through status polling. An immediate implicit
		// recheck can otherwise re-offer the same corrupt artifact as available.
		m.nextCheck = m.now().Add(checkInterval)
		return
	}
	if m.stagedPath != "" && m.stagedPath != path {
		_ = os.Remove(m.stagedPath)
	}
	m.stagedPath = path
	m.compatibilityBlock = nil
	m.compatibilityOffer = ""
	m.stagedSigned = append([]byte(nil), raw...)
	copy := *m.status.Offer
	m.status.StagedOffer = &copy
	m.status.State = "staged"
	m.status.Message = "新版制品已核验并暂存；尚未替换或重启程序。"
	if m.activate != nil {
		_ = m.beginActivateLocked()
	}
}

// EnableActivation is called once by the trusted supervised local startup.
// The ordinary and remote consoles cannot configure a stop or install action.
// SetSupervisedChild is called from local startup only; it adds diagnostics,
// never authority over an installation.
func (m *Manager) SetSupervisedChild(c *SupervisedChild) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.Supervisor = c.supervisorReport()
}

// SetReadiness connects the managed host's read-only safety projection. It
// never configures activation authority. The same projection is re-evaluated
// at both explicit action boundaries and again under the final admission gate.
func (m *Manager) SetReadiness(fn func(context.Context, string, bool) domain.UpdateReadiness) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readiness = fn
}
func (m *Manager) checkReadinessLocked(phase string, verify bool) *domain.UpdateReadiness {
	if m.readiness == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	defer cancel()
	r := m.readiness(ctx, phase, verify)
	r.Phase = phase
	if phase == "activation" && m.compatibilityBlock != nil && m.status.Offer != nil && m.status.Offer.ID == m.compatibilityOffer {
		r.Blockers = append(r.Blockers, *m.compatibilityBlock)
		r.Ready = false
	}
	if r.Blockers == nil {
		r.Blockers = []domain.UpdateIssue{}
	}
	if r.Notices == nil {
		r.Notices = []domain.UpdateIssue{}
	}
	if r.CheckedAt.IsZero() {
		r.CheckedAt = m.now()
	}
	if len(r.Blockers) != 0 {
		r.Ready = false
	}
	m.status.Readiness = &r
	return &r
}
func (m *Manager) observeReadinessLocked() {
	if m.handoffUnresolved {
		return
	}
	var phase string
	switch m.status.State {
	case "available":
		phase = "download"
	case "staged":
		phase = "activation"
	default:
		return
	}
	r := m.checkReadinessLocked(phase, false)
	if r != nil && r.Ready && m.status.FailureCode == "readiness_blocked" {
		m.status.FailureCode = ""
		if phase == "activation" {
			m.status.Message = "已核验并暂存；当前预检通过，可重试安全激活，尚未安装。"
		} else {
			m.status.Message = "发现已验证的新版本。"
		}
	}
}
func (m *Manager) requireReadinessLocked(phase string) error {
	r := m.checkReadinessLocked(phase, true)
	if r == nil || r.Ready {
		return nil
	}
	m.status.FailureCode = "readiness_blocked"
	if phase == "download" {
		m.status.Message = "尚未下载：更新安全预检未通过，详见阻断项。"
	} else {
		m.status.Message = "已核验暂存，但尚未安装：激活预检未通过，详见阻断项。"
	}
	return &domain.UpdateBlocked{Readiness: *r}
}

func (m *Manager) EnableActivation(fn func(string, []byte, string) error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fn != nil {
		m.activate = fn
		m.status.CanActivate = true
	}
}
func (m *Manager) beginActivateLocked() error {
	if err := m.requireReadinessLocked("activation"); err != nil {
		return err
	}
	offerID, raw, stage, fn := m.status.Offer.ID, append([]byte(nil), m.signed...), m.stagedPath, m.activate
	m.status.State = "activating"
	m.status.RestartConfirmed = false
	m.status.FailureCode = ""
	m.status.Message = "已核验，正在确认任务安全停止并准备重启。"
	go func() {
		err := fn(offerID, raw, stage)
		if err == nil {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.status.State = "staged"
		m.status.RestartConfirmed = false
		m.status.Message = "未安装：安全激活交接未通过；已保留核验暂存制品和当前程序。"
		var blocked *domain.UpdateBlocked
		if errors.Is(err, ErrHandoffUnresolved) {
			m.handoffUnresolved = true
			m.status.FailureCode = "activation_handoff_unresolved"
			m.status.Message = "安全交接结果未知；保持执行入口关闭，保留原见证和制品。"
			m.status.Readiness = &domain.UpdateReadiness{Phase: "activation", CheckedAt: m.now(), Ready: false, Blockers: []domain.UpdateIssue{{Code: "activation_handoff_unresolved", Kind: "supervisor", Message: "无法确认原监督器收据或保全见证。", Impact: "禁止重复激活、执行和变更，保留全部成果。", Action: "核对原监督器及维护回执，正常停止后恢复；不要删除见证。"}}, Notices: []domain.UpdateIssue{}}
			return
		}
		if errors.As(err, &blocked) {
			r := blocked.Readiness
			for _, issue := range r.Blockers {
				if issue.Code == "target_compatibility_unverified" {
					copy := issue
					m.compatibilityBlock = &copy
					m.compatibilityOffer = offerID
				}
			}
			m.status.Readiness = &r
			m.status.FailureCode = "readiness_blocked"
			m.status.Message = "未安装：激活前安全预检未通过，详见阻断项。"
		} else if m.readiness != nil {
			m.status.FailureCode = "activation_handoff_unconfirmed"
			m.status.Readiness = &domain.UpdateReadiness{Phase: "activation", CheckedAt: m.now(), Ready: false, Blockers: []domain.UpdateIssue{{Code: "activation_handoff_unconfirmed", Kind: "supervisor", Message: "安全激活交接未确认。", Impact: "保留当前程序、暂存制品和项目成果。", Action: "核对监督器及原执行回执，再手动重试。"}}, Notices: []domain.UpdateIssue{}}
		}
		if errors.Is(err, ErrRelayPreflight) {
			m.status.FailureCode = "relay_preflight"
			m.status.Message = "未安装：中继配置预检失败。请核对原配置及专属权限，再重试；未更换或停止原程序。"
		}
	}()
	return nil
}

// RetryActivation is a separate explicit user action. Transport retries of
// the earlier download request cannot initiate another stop attempt.
func (m *Manager) RetryActivation(id string) (Status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handoffUnresolved || m.activate == nil || m.status.Offer == nil || m.status.Offer.ID != id || m.status.State != "staged" {
		return m.copyStatus(), errors.New("no verified staged activation")
	}
	if err := m.beginActivateLocked(); err != nil {
		return m.copyStatus(), err
	}
	return m.copyStatus(), nil
}

// MarkRestarting is called only after a validated, fenced supervisor handoff
// was written. Merely requesting activation is not proof of expected restart.
func (m *Manager) MarkRestarting(id string) {
	m.mu.Lock()
	if m.status.State != "activating" || m.status.Offer == nil || m.status.Offer.ID != id {
		m.mu.Unlock()
		return
	}
	m.status.RestartConfirmed = true
	m.status.Message = "已确认重启交接，正在自动重连。"
	observed := make(chan struct{})
	m.restartObserved = observed
	m.mu.Unlock()
	// Bounded opportunity for a read-only status poll before the old
	// listener closes. No browser acknowledgement is required for restart.
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-observed:
	case <-timer.C:
	case <-m.ctx.Done():
	}
	m.mu.Lock()
	if m.restartObserved == observed {
		m.restartObserved = nil
	}
	m.mu.Unlock()
}
