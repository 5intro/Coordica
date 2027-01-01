package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/process"
)

const preservationProtocol = "coordica-stationary-candidate-v1"
const preservationCapabilityFile = "supervisor-preservation-v1.json"
const PreservationProbeMarker = "preservation-probe-pending.json"

type preservationSupervisor struct {
	Nonce                    string `json:"nonce"`
	Protocol                 string `json:"protocol"`
	StoppedBackupAndRollback bool   `json:"stopped_backup_and_rollback"`
}

func (c *SupervisedChild) SupportsStationaryPreservation() bool {
	if c == nil {
		return false
	}
	var proof preservationSupervisor
	report := c.supervisorReport()
	return report.State == "managed" && report.Build != nil && report.Build.Clean &&
		readControl(c.dir, preservationCapabilityFile, &proof) == nil && proof.Nonce == c.nonce && proof.Protocol == preservationProtocol && proof.StoppedBackupAndRollback
}

type PreservationCompatibility struct {
	Protocol               string `json:"protocol"`
	APIVersion             string `json:"api_version"`
	DataSchema             int    `json:"data_schema"`
	Commit                 string `json:"commit"`
	StationaryCandidates   bool   `json:"stationary_candidates"`
	DeliveryOutcomeVersion int    `json:"delivery_outcome_version,omitempty"`
}

// Compatibility is a static statement of this executable's persisted-state
// contract; its CLI entry has no data, model, Git or network operations.
func Compatibility(apiVersion string, schema int) PreservationCompatibility {
	b := CurrentBuild()
	return PreservationCompatibility{Protocol: preservationProtocol, APIVersion: apiVersion, DataSchema: schema, Commit: b.Commit, StationaryCandidates: b.Clean, DeliveryOutcomeVersion: domain.DeliveryOutcomeContractVersion}
}
func compatibilityMatches(b PreservationCompatibility, offer Offer, apiVersion string, schema int, deliveryVersion ...int) bool {
	return b.Protocol == preservationProtocol && b.APIVersion == apiVersion && b.DataSchema == schema && b.Commit == offer.Commit && b.StationaryCandidates && (len(deliveryVersion) == 0 || deliveryVersion[0] == 0 || b.DeliveryOutcomeVersion == deliveryVersion[0])
}
func preservationBlock(code, message, action string) error {
	return &domain.UpdateBlocked{Readiness: domain.UpdateReadiness{Phase: "activation", CheckedAt: time.Now(), Ready: false, Blockers: []domain.UpdateIssue{{Code: code, Kind: "compatibility", Message: message, Impact: "保留当前程序、原候选和已核验暂存制品，不触发任何项目执行。", Action: action}}, Notices: []domain.UpdateIssue{}}}
}

// ValidatePreservationTarget re-verifies the signed staged executable, then
// runs only its static compatibility command from a fresh private directory.
// It passes no project paths, credentials, control nonce or model environment.
// An unresolved process tree is durably fenced, never mistaken for a refusal.
func (c *SupervisedChild) ValidatePreservationTarget(ctx context.Context, apiVersion string, schema int, offerID string, signed []byte, stagedPath string, deliveryVersion ...int) (string, error) {
	if !c.SupportsStationaryPreservation() {
		return "", preservationBlock("supervisor_backup_unverified", "监督器无法证明静止候选保全与回滚能力。", "核对监督器版本及官方维护说明，保留候选。")
	}
	target, err := os.Executable()
	if err != nil {
		return "", err
	}
	p, err := prepareActivation(signed, ConfiguredKey(), time.Now(), CurrentBuild(), apiVersion, offerID, target, stagedPath)
	if err != nil {
		return "", err
	}
	return runPreservationProbe(ctx, p, apiVersion, schema, deliveryVersion...)
}

func runPreservationProbe(ctx context.Context, p preparedActivation, apiVersion string, schema int, deliveryVersion ...int) (string, error) {
	marker := filepath.Join(filepath.Dir(p.candidate), PreservationProbeMarker)
	if _, e := os.Lstat(marker); !errors.Is(e, os.ErrNotExist) {
		return "", preservationBlock("compatibility_probe_unsettled", "先前兼容性检查的停止证据未确认。", "核对原兼容性检查进程树与维护记录；不得删除未核对回执。")
	}
	dir, err := os.MkdirTemp(filepath.Dir(p.candidate), ".compatibility-")
	if err != nil {
		return "", err
	}
	removeDir := true
	defer func() {
		if removeDir {
			_ = os.RemoveAll(dir)
		}
	}()
	if err = localfile.Protect(dir); err != nil {
		return "", err
	}
	name := "compatibility"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	executable := filepath.Join(dir, name)
	input, err := openRegular(p.candidate)
	if err != nil {
		return "", err
	}
	out, err := os.OpenFile(executable, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		input.Close()
		return "", err
	}
	err = verifyArtifact(input, out, p.offer.Artifact)
	err = errors.Join(err, out.Sync(), out.Close(), input.Close())
	if err != nil {
		return "", err
	}
	if err = localfile.WritePrivate(marker, []byte(p.offer.ID)); err != nil {
		return "", err
	}
	env := []string{"HOME=" + dir, "USERPROFILE=" + dir, "TMP=" + dir, "TEMP=" + dir, "PATH="}
	for _, key := range []string{"SystemRoot", "WINDIR"} {
		if v, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+v)
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	session, err := process.Start(probeCtx, process.Spec{Executable: executable, Args: []string{"update-compatibility"}, Dir: dir, Env: env, MaxLineBytes: 4096, RawOutput: true})
	if err != nil {
		_ = os.Remove(marker)
		return "", preservationBlock("target_compatibility_probe_failed", "无法启动已验签制品的静态兼容性检查。", "等待兼容签名制品或使用官方维护路径。")
	}
	_ = session.CloseInput()
	var output []byte
	bad := false
	for v := range session.Output() {
		if v.Stream != "stdout" || len(output)+len(v.Line) > 4096 {
			bad = true
			session.Stop()
			continue
		}
		output = append(output, v.Line...)
	}
	result, err := session.Wait()
	if !result.TreeStopped || errors.Is(err, process.ErrTreeNotStopped) {
		removeDir = false
		return "", preservationBlock("compatibility_probe_unsettled", "兼容性检查执行树尚未确认停止。", "核对原检查进程树，保留维护回执，不强制升级。")
	}
	if e := os.Remove(marker); e != nil {
		return "", e
	}
	if !bad && (result.Canceled || errors.Is(probeCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return "", preservationBlock("target_compatibility_probe_failed", "兼容性检查未完成，但执行树已确认停止。", "保留候选与暂存制品；核对本机资源后明确重试。")
	}
	var b PreservationCompatibility
	if bad || err != nil || result.ExitCode != 0 || strict(output, &b) != nil || !compatibilityMatches(b, p.offer, apiVersion, schema, deliveryVersion...) {
		return "", preservationBlock("target_compatibility_unverified", "已验签的目标构建没有证明与当前候选保全协议及数据模式兼容。", "保留暂存制品和全部项目成果，等待明确兼容的签名版本。")
	}
	return p.offer.Commit, nil
}
