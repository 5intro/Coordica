package selfupdate

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"strings"
)

const updateKeyEnv = "COORDICA_UPDATE_PUBLIC_KEY"

// TrustReport contains only a bounded source label and the public key's
// SHA-256 fingerprint (never the encoded key or process environment).
type TrustReport struct {
	Source      string `json:"source"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func keyFingerprint(key ed25519.PublicKey) string {
	if len(key) != ed25519.PublicKeySize {
		return ""
	}
	digest := sha256.Sum256(key)
	return hex.EncodeToString(digest[:])
}

func configuredTrust(encoded string, configured bool) (ed25519.PublicKey, TrustReport) {
	source := "configured"
	if !configured {
		encoded = officialReleasePublicKey
		source = "builtin"
	}
	encoded = strings.TrimSpace(encoded)
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize {
		if configured && encoded == "" {
			return nil, TrustReport{Source: "empty_override"}
		}
		if configured {
			return nil, TrustReport{Source: "invalid_override"}
		}
		return nil, TrustReport{Source: "missing_builtin"}
	}
	return ed25519.PublicKey(key), TrustReport{Source: source, Fingerprint: keyFingerprint(key)}
}

// ConfiguredTrust is the exact same trust selection as ConfiguredKey.
func ConfiguredTrust() (ed25519.PublicKey, TrustReport) {
	encoded, configured := os.LookupEnv(updateKeyEnv)
	return configuredTrust(encoded, configured)
}

func trustProblem(report TrustReport) (string, string) {
	switch report.Source {
	case "empty_override":
		return "empty_key_override", "启动配置显式设置了空发布公钥；已停止更新。请核对原启动器，确认其支持内置公钥后移除空的覆盖设置，再正常重启。"
	case "invalid_override":
		return "invalid_key_override", "启动配置的发布公钥格式无效；已停止更新。请通过可信维护者核对公开公钥，修正原启动配置后正常重启。"
	case "missing_builtin":
		return "missing_key", "此程序缺少有效的可信发布公钥；请核对当前提交与对应版本的启动说明。"
	default:
		return "missing_key", "尚未配置可信发布公钥，不会检查或安装更新。"
	}
}

type SupervisorReport struct {
	State string       `json:"state"`
	Build *Build       `json:"build,omitempty"`
	Trust *TrustReport `json:"trust,omitempty"`
}

type supervisorDiagnostic struct {
	Nonce string      `json:"nonce"`
	Build Build       `json:"build"`
	Trust TrustReport `json:"trust"`
}

const supervisorDiagnosticFile = "supervisor-diagnostic.json"

func launchTrust(key ed25519.PublicKey) TrustReport {
	_, report := ConfiguredTrust()
	if report.Fingerprint != keyFingerprint(key) {
		report = TrustReport{Source: "locally_provided", Fingerprint: keyFingerprint(key)}
	}
	return report
}

func (c *SupervisedChild) supervisorReport() SupervisorReport {
	if c == nil {
		return SupervisorReport{State: "foreground"}
	}
	// Older supervisors never create this optional report. Do not infer a
	// version or fallback trust source from the child's version or its env.
	var d supervisorDiagnostic
	if err := readControl(c.dir, supervisorDiagnosticFile, &d); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SupervisorReport{State: "legacy_or_unknown"}
		}
		return SupervisorReport{State: "diagnostic_unverified"}
	}
	key := ConfiguredKey()
	if d.Nonce != c.nonce || d.Trust.Fingerprint == "" || d.Trust.Fingerprint != keyFingerprint(key) {
		return SupervisorReport{State: "diagnostic_unverified"}
	}
	switch d.Trust.Source {
	case "builtin", "configured", "locally_provided":
	default:
		return SupervisorReport{State: "diagnostic_unverified"}
	}
	// Even a version with unavailable build provenance is reported honestly.
	if !revisionRE.MatchString(d.Build.Commit) {
		d.Build.Commit = ""
		d.Build.Clean = false
	}
	if !tagRE.MatchString(d.Build.Tag) {
		d.Build.Tag = ""
	}
	if ArtifactName(d.Build.Platform) == "" {
		d.Build.Platform = ""
		d.Build.Clean = false
	}
	if d.Build.Time.IsZero() {
		d.Build.Clean = false
	}
	return SupervisorReport{State: "managed", Build: &d.Build, Trust: &d.Trust}
}
