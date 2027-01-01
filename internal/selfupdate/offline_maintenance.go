package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/filelock"
	"coordica/internal/localfile"
)

// The CLI supplies only the original local launch configuration. The signed
// helper itself is the exact new executable; HTTP cannot enter this path.
type OfflineMaintenanceConfig struct {
	SupervisorConfig
	ManifestPath, SourceManifestPath, Confirm string
	LiveConsole                               string
	OwnerToken                                func() (string, error)
	Inspect                                   func(context.Context) (OfflineStateProof, error)
	WriteWitness                              func(context.Context, string, string, OfflineStateProof) error
	ClearWitness                              func(context.Context, string) error
}
type OfflineStateProof struct {
	Readiness      domain.UpdateReadiness
	StateDigest    string
	IdentityDigest string
	LiveDigest     string
	ProjectID      string
	ProjectVersion int64
}
type OfflineMaintenancePreview struct {
	Source               Build                      `json:"source"`
	TargetCommit         string                     `json:"target_commit"`
	TargetTag            string                     `json:"target_tag"`
	TargetPath           string                     `json:"target_path"`
	DataPath             string                     `json:"data_path"`
	TrustFingerprint     string                     `json:"trust_fingerprint"`
	Readiness            domain.UpdateReadiness     `json:"readiness"`
	Supervisor           *LegacySupervisor          `json:"supervisor,omitempty"`
	ConfirmationDigest   string                     `json:"confirmation_digest,omitempty"`
	ProcessConflicts     []MaintenanceProcessStatus `json:"process_conflicts,omitempty"`
	IndependentProcesses []MaintenanceProcessStatus `json:"independent_processes,omitempty"`
}
type offlineInspection struct {
	preview     OfflineMaintenancePreview
	prepared    preparedActivation
	source      Build
	proof       OfflineStateProof
	receipt     childReceipt
	live        *liveProcessProof
	sourceSHA   string
	held        map[string]heldBackupLock
	releaseData func()
}

func maintenanceIssue(code, msg, action string) domain.UpdateIssue {
	return domain.UpdateIssue{Code: code, Kind: "maintenance", Message: msg, Impact: "保留原程序、原身份、所有项目成果；不触发提交或派发。", Action: action}
}
func ensureCanonicalExisting(path string, dir bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("dedicated maintenance path must be canonical")
	}
	actual, e := filepath.EvalSymlinks(path)
	if e != nil || !strings.EqualFold(filepath.Clean(actual), path) {
		return errors.New("maintenance path missing or linked")
	}
	info, e := os.Lstat(path)
	if e != nil || info.Mode()&os.ModeSymlink != 0 || dir && !info.IsDir() || !dir && !info.Mode().IsRegular() {
		return errors.New("maintenance path has unexpected type")
	}
	return nil
}
func requireExistingLock(path string) (heldBackupLock, error) {
	var v heldBackupLock
	if e := ensureCanonicalExisting(path, false); e != nil {
		return v, e
	}
	info, e := os.Lstat(path)
	if e != nil || info.Size() != 0 {
		return v, errors.New("expected original empty ownership lock")
	}
	v.mode = info.Mode()
	v.modified = info.ModTime()
	v.private = localfile.CheckPrivate(path) == nil
	return v, nil
}
func lockOfflineData(data string) (map[string]heldBackupLock, func(), error) {
	files := []string{"center.lock"}
	if info, e := os.Lstat(filepath.Join(data, "local-agent")); e == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, nil, errors.New("embedded executor directory is not original")
		}
		files = append(files, "local-agent/runner.lock")
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, nil, e
	}
	held := map[string]heldBackupLock{}
	var releases []func()
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
		releases = nil
	}
	for _, name := range files {
		path := filepath.Join(data, filepath.FromSlash(name))
		v, e := requireExistingLock(path)
		if e != nil {
			release()
			return nil, nil, e
		}
		unlock, e := filelock.AcquireExisting(path)
		if e != nil {
			release()
			return nil, nil, errors.New("original Center or embedded Runner still owns data or cannot confirm stop")
		}
		releases = append(releases, unlock)
		held[name] = v
	}
	return held, release, nil
}
func offlineConfirmation(c OfflineMaintenanceConfig, o offlineInspection) string {
	// Bind private stable receipts and exact original arguments without exposing
	// owner credentials, private configuration bytes or raw command values.
	binding := ""
	if o.live != nil {
		binding = o.live.supervisorBinding
	}
	raw, _ := json.Marshal(struct {
		Source, Target, TargetPath, DataPath, SourceSHA, State, Identity, OfferID, Nonce, SupervisorBinding string
		PID                                                                                                 int
		Args                                                                                                []string
	}{o.source.Commit, o.prepared.offer.Commit, c.Target, c.Data, o.sourceSHA, o.proof.LiveDigest, o.proof.IdentityDigest, o.prepared.offer.ID, o.receipt.Nonce, binding, o.receipt.PID, c.Args})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func inspectOffline(ctx context.Context, c OfflineMaintenanceConfig, self string, live bool, original *liveProcessProof) (offlineInspection, error) {
	var o offlineInspection
	o.preview = OfflineMaintenancePreview{TargetPath: c.Target, DataPath: c.Data, TrustFingerprint: keyFingerprint(c.Key), Readiness: domain.UpdateReadiness{Phase: "offline_maintenance", CheckedAt: time.Now(), Blockers: []domain.UpdateIssue{}, Notices: []domain.UpdateIssue{}}}
	deny := func(code, msg, action string, err error) (offlineInspection, error) {
		if o.live != nil {
			o.live.close()
			o.live = nil
		}
		if o.releaseData != nil {
			o.releaseData()
			o.releaseData = nil
		}
		o.preview.Readiness.Ready = false
		o.preview.ConfirmationDigest = ""
		o.preview.Readiness.Blockers = append(o.preview.Readiness.Blockers, maintenanceIssue(code, msg, action))
		return o, err
	}
	if _, e := os.Lstat(c.Target + ".update.pending"); !errors.Is(e, os.ErrNotExist) {
		return deny("prior_activation_unresolved", "原安装存在未结更新收据。", "先核对原监督器维护记录，不要删除标记。", errors.New("prior activation unsettled"))
	}
	sourceRaw, e := readSignedEnvelope(c.SourceManifestPath)
	if e != nil {
		return deny("source_manifest_missing", "缺少原正式签名发布清单。", "从原发布版本取得其签名清单。", e)
	}
	o.source, _, e = verifyHistoricalSource(sourceRaw, c.Key, time.Now(), c.Target)
	if e != nil {
		return deny("source_identity_unverified", "原程序未通过指定旧版签名和制品身份校验。", "核对原 P3.2/P3.4 正式制品及签名清单，不替换其他程序。", e)
	}
	o.preview.Source = o.source
	newRaw, e := readSignedEnvelope(c.ManifestPath)
	if e != nil {
		return deny("target_manifest_missing", "缺少新版官方签名清单。", "从官方发布版本取得签名清单。", e)
	}
	sum := sha256.Sum256(newRaw)
	o.prepared, e = prepareActivation(newRaw, c.Key, time.Now(), o.source, c.APIVersion, hex.EncodeToString(sum[:]), c.Target, self)
	if e != nil {
		return deny("signed_target_unverified", "新版辅助程序与官方签名制品不匹配。", "重新核对可信签名制品及 SHA256；不要关闭校验。", e)
	}
	o.preview.TargetCommit = o.prepared.offer.Commit
	o.preview.TargetTag = o.prepared.offer.Tag
	if o.preview.TargetCommit != CurrentBuild().Commit || !CurrentBuild().Clean {
		return deny("helper_build_unverified", "维护入口不是该签名制品的实际运行构建。", "使用独立下载的同一正式 Windows 制品。", errors.New("helper build mismatch"))
	}
	oldHash := sha256.Sum256(sourceRaw)
	o.sourceSHA = hex.EncodeToString(oldHash[:])
	o.receipt, e = findMaintenanceReceipt(c.Target, o.source)
	if e != nil {
		return deny("supervisor_receipt_unverified", "无法核对原旧监督器最近一次完整启动收据。", "用原监督方式安全启动并退出，保留原收据；不要强制终止。", e)
	}
	inventoryCode := "maintenance_process_conflict"
	if !live {
		inventoryCode = "old_process_unconfirmed"
	}
	inventoryMessage := "存在关联进程或无法确认其归属；请查看 process_conflicts 中的 PID、角色及原因。"
	inventoryAction := "无需关闭已核实独立 MCP；请核对冲突进程的本机角色，正常退出关联实例后重新预检。不要自动结束同名进程。"
	checkInventory := func() error {
		proof := original
		if live {
			proof = o.live
		}
		inventory, err := inspectMaintenanceInventory(c.Target, c.Data, proof, live, []string{o.prepared.incumbentSHA, o.prepared.offer.Artifact.SHA256})
		o.preview.ProcessConflicts = inventory.Conflicts
		o.preview.IndependentProcesses = inventory.Independent
		return err
	}
	if live {
		o.live, e = verifyLiveProcesses(c.Target, c.Data, c.Args, o.receipt)
		if o.live != nil && o.live.supervisor.Layout != "" {
			o.preview.Supervisor = &o.live.supervisor
		}
		if e != nil {
			code, msg, action := legacyLaunchIssue(e)
			return deny(code, msg, action, e)
		}

	} else {
		if original == nil || original.childPID != uint32(o.receipt.PID) {
			return deny("old_process_unconfirmed", "原进程身份无法与确认记录对应。", "保留原安装，重新预检。", errors.New("original receipt changed"))
		}
		if err := checkInventory(); err != nil {
			return deny(inventoryCode, inventoryMessage, inventoryAction, err)
		}
		o.held, o.releaseData, e = lockOfflineData(c.Data)
		if e != nil {
			return deny("data_owner_unconfirmed", "Center 或内置 Runner 原数据锁未释放。", "按原正常退出方式停止所有旧进程，保留回执。", e)
		}
	}
	if live {
		if err := checkInventory(); err != nil {
			return deny(inventoryCode, inventoryMessage, inventoryAction, err)
		}
	}
	if _, e = os.Lstat(filepath.Join(c.Data, "update-preservation-witness.json")); !errors.Is(e, os.ErrNotExist) {
		return deny("prior_preservation_witness", "原数据存在未结候选保全见证。", "核对原维护收据，不能覆盖或清除。", errors.New("prior preservation witness unresolved"))
	}
	o.proof, e = c.Inspect(ctx)
	if e != nil {
		return deny("state_readiness_unavailable", "无法完整核对原所有权与项目持久记录。", "在原程序核对身份、授权及停止回执，保留全部成果。", e)
	}
	o.preview.Readiness = o.proof.Readiness
	o.preview.Readiness.Phase = "offline_maintenance"
	if !o.proof.Readiness.Ready || len(o.proof.Readiness.Blockers) != 0 || !digestRE.MatchString(o.proof.StateDigest) || !digestRE.MatchString(o.proof.IdentityDigest) {
		o.preview.Readiness.Ready = false
		if len(o.preview.Readiness.Blockers) == 0 {
			o.preview.Readiness.Blockers = append(o.preview.Readiness.Blockers, maintenanceIssue("state_digest_unavailable", "无法核对原持久状态摘要。", "保留原数据并核对所有权。"))
		}
		if o.releaseData != nil {
			o.releaseData()
			o.releaseData = nil
		}
		if o.live != nil {
			o.live.close()
			o.live = nil
		}
		return o, errors.New("original project readiness blocked")
	}
	if !digestRE.MatchString(o.proof.LiveDigest) || o.proof.ProjectID == "" || o.proof.ProjectVersion <= 0 {
		return deny("state_digest_unavailable", "无法核对原项目版本与活态持久摘要。", "保留原项目与原身份。", errors.New("missing project authority"))
	}
	if live {
		token, err := c.OwnerToken()
		if err != nil {
			return deny("legacy_owner_identity_unavailable", "无法核对原 Owner 身份。", "保留原身份并使用原 Center 正常启动。", err)
		}
		if e = liveOwnerProbe(ctx, o.live.childPID, c.LiveConsole, token, o.source, o.proof.ProjectID, o.proof.ProjectVersion, c.Data); e != nil {
			return deny("legacy_live_owner_unverified", "无法核对原进程上实际 Owner 接口与暂停项目。", "检查原本机控制台及原身份；不得改用其他服务。", e)
		}
	}
	if err := checkInventory(); err != nil {
		return deny(inventoryCode, inventoryMessage, inventoryAction, err)
	}
	o.preview.ConfirmationDigest = offlineConfirmation(c, o)
	return o, nil
}

// OfflineMaintenance supports only exact historically signed Windows source
// builds and a separate, currently signed successor. Inspection writes no
// business records or configuration. Applying holds the original installation
// lease continuously, backs up old data before adding a witness, and uses the
// ordinary supervised readiness/rollback protocol, never force-stops.
func OfflineMaintenance(ctx context.Context, c OfflineMaintenanceConfig, out io.Writer) error {
	if runtime.GOOS != "windows" || len(c.Args) == 0 || c.Args[0] != "serve" || c.Inspect == nil || c.WriteWitness == nil || c.ClearWitness == nil || c.OwnerToken == nil || c.LiveConsole == "" || out == nil {
		return errors.New("offline maintenance supports dedicated Windows Center installations only")
	}
	if strings.EqualFold(c.Data, filepath.Dir(c.Target)) {
		return errors.New("data directory must not be installation directory")
	}
	if e := validateSupervisorConfig(c.SupervisorConfig); e != nil {
		return e
	}
	official, e := base64.StdEncoding.Strict().DecodeString(officialReleasePublicKey)
	if e != nil || keyFingerprint(c.Key) != keyFingerprint(official) {
		return errors.New("offline maintenance requires the official trusted release key")
	}
	self, e := os.Executable()
	if e != nil {
		return e
	}
	for _, v := range []struct {
		path string
		dir  bool
	}{{c.Target, false}, {c.Data, true}, {self, false}, {c.ManifestPath, false}, {c.SourceManifestPath, false}} {
		if e = ensureCanonicalExisting(v.path, v.dir); e != nil {
			return e
		}
	}
	targetInfo, e := os.Stat(c.Target)
	if e != nil {
		return e
	}
	selfInfo, e := os.Stat(self)
	if e != nil || os.SameFile(targetInfo, selfInfo) {
		return errors.New("use a separate signed maintenance executable")
	}
	if rel, e := filepath.Rel(c.Data, self); e == nil && filepath.IsLocal(rel) {
		return errors.New("maintenance executable must be outside original mutable data")
	}
	// A fresh attestation is obtained only while the original child and its
	// specific supervisor are both running. Process handles remain held; no
	// persisted or replayable token can authorize a different installation.
	live, e := inspectOffline(ctx, c, self, true, nil)
	if live.live != nil {
		defer live.live.close()
	}
	if err := json.NewEncoder(out).Encode(live.preview); err != nil {
		return err
	}
	if e != nil {
		return errors.New("original live maintenance inspection blocked; preserve installation")
	}
	if c.Confirm == "" {
		return nil
	}
	if c.Confirm != live.preview.ConfirmationDigest {
		return errors.New("live maintenance confirmation changed; inspect exact original data again")
	}
	fmt.Fprintln(out, "请在原窗口正常退出旧程序及其监督器；维护程序不会强制结束。最多等待五分钟。")
	wait, cancel := context.WithTimeout(ctx, 5*time.Minute)
	e = live.live.waitStopped(wait)
	cancel()
	if e != nil {
		return e
	}
	if _, e = requireExistingLock(c.Target + ".update.lock"); e != nil {
		return errors.New("original dedicated supervisor ownership lock missing")
	}
	unlock, e := filelock.AcquireExisting(c.Target + ".update.lock")
	if e != nil {
		return errors.New("original supervisor still owns installation or cannot confirm stop")
	}
	defer unlock()
	o, e := inspectOffline(ctx, c, self, false, live.live)
	if o.releaseData != nil {
		defer o.releaseData()
	}
	if err := json.NewEncoder(out).Encode(o.preview); err != nil {
		return err
	}
	if e != nil {
		return errors.New("stopped maintenance inspection blocked; preserve original installation")
	}
	if o.receipt != live.receipt || o.sourceSHA != live.sourceSHA || o.prepared.offer.ID != live.prepared.offer.ID || o.proof.IdentityDigest != live.proof.IdentityDigest || o.proof.LiveDigest != live.proof.LiveDigest || o.proof.ProjectID != live.proof.ProjectID || o.proof.ProjectVersion != live.proof.ProjectVersion {
		return errors.New("original launch, authority or persisted ledger changed since live attestation; no program replaced")
	}
	// A process that appeared after confirmation must not be silently ignored.
	recheck := func() error {
		inventory, err := inspectMaintenanceInventory(c.Target, c.Data, live.live, false, []string{o.prepared.incumbentSHA, o.prepared.offer.Artifact.SHA256})
		if err != nil {
			o.preview.Readiness.Ready = false
			o.preview.ConfirmationDigest = ""
			o.preview.ProcessConflicts = inventory.Conflicts
			o.preview.IndependentProcesses = inventory.Independent
			o.preview.Readiness.Blockers = append(o.preview.Readiness.Blockers, maintenanceIssue("old_process_unconfirmed", "停机后发现新的关联进程或无法确认归属。", "保留原安装及数据，核对后按原入口恢复，重新预检。"))
			if writeErr := json.NewEncoder(out).Encode(o.preview); writeErr != nil {
				return writeErr
			}
			return errors.New("maintenance process ownership changed; no program replaced")
		}
		return nil
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = recheck(); e != nil {
		return e
	}
	expected, e := readInstalledBuild(self)
	if e != nil {
		return e
	}
	backup, e := backupStoppedDataHeld(ctx, c.Data, o.held)
	if e != nil {
		return errors.New("complete stopped-data backup could not be verified")
	}
	currentProof, e := c.Inspect(ctx)
	if e != nil || !currentProof.Readiness.Ready || currentProof.StateDigest != o.proof.StateDigest || currentProof.IdentityDigest != o.proof.IdentityDigest {
		return errors.New("original state or identity changed after backup; no program replaced")
	}
	if e = recheck(); e != nil {
		return e
	}
	pendingPath := c.Target + ".update.pending"
	root, e := os.MkdirTemp(filepath.Dir(c.Target), ".coordica-supervision-")
	if e != nil {
		return e
	}
	if e = localfile.Protect(root); e != nil {
		return e
	}
	if e = writeControl(filepath.Dir(pendingPath), filepath.Base(pendingPath), map[string]string{"offer_id": o.prepared.offer.ID, "old_commit": o.source.Commit, "new_commit": o.prepared.offer.Commit, "control_dir": root, "data": c.Data, "backup": backup}); e != nil {
		return e
	}
	// The pending handoff is durable before we modify the active data copy.
	// The pristine old backup intentionally contains no new witness.
	if e = c.WriteWitness(ctx, o.source.Commit, o.prepared.offer.Commit, o.proof); e != nil {
		return errors.New("preservation witness could not be bound; retain pending receipt and complete old backup")
	}

	var children []*managedProcess
	defer func() {
		for _, child := range children {
			<-child.done
		}
	}()
	launch := func(b Build) (*managedProcess, error) {
		child, e := launchManaged(c.SupervisorConfig, root, b)
		if e == nil {
			children = append(children, child)
		}
		return child, e
	}
	var next *managedProcess
	result, activationErr := activateFromStoppedBackup(ctx, o.prepared, c.Data, backup, func() (bool, error) {
		// Backup and replacement ran while both old data locks remained owned.
		// Hand off only now to the signed new supervised application.
		o.releaseData()
		next, e = launch(expected)
		if e != nil {
			return true, e
		}
		if e = next.awaitReady(ctx); e == nil {
			return false, nil
		}
		select {
		case <-next.done:
			if lockErr := confirmDataReleased(c.Data, "serve"); lockErr != nil {
				return false, errors.Join(e, lockErr)
			}
			if _, release, lockErr := lockOfflineData(c.Data); lockErr != nil {
				return false, errors.Join(e, lockErr)
			} else {
				release()
			}
			return true, e
		case <-time.After(childTimeout + time.Second):
			return false, e
		}
	})
	if e = writeControl(root, "maintenance-result.json", result); e != nil {
		return errors.New("maintenance result could not be persisted; preserve recovery receipts")
	}
	if activationErr != nil {
		// Only a positively verified old binary or a confirmed full rollback allows
		// clearing our own pending handoff. Keep all recovery material otherwise.
		if result.State == "rolled_back" || result.State == "" && checkDigest(c.Target, o.prepared.incumbentSHA, maxArtifact) == nil {
			if result.State == "" {
				if e = c.ClearWitness(ctx, o.source.Commit); e != nil {
					return errors.New("old state still requires maintenance witness reconciliation")
				}
			}
			proof, verifyErr := c.Inspect(ctx)
			if verifyErr != nil || !proof.Readiness.Ready || proof.StateDigest != o.proof.StateDigest || proof.IdentityDigest != o.proof.IdentityDigest {
				return errors.New("restored ledger or external identity differs; retain pending receipt and stop without starting old program")
			}
			if e = os.Remove(pendingPath); e != nil {
				return e
			}
			fmt.Fprintln(out, "维护未安装；原程序与数据已保留或回滚。")
			return errors.New("offline activation stopped or rolled back")
		}
		return errors.New("activation result unsettled; preserve original backup and pending receipt")
	}
	if e = os.Remove(pendingPath); e != nil {
		return e
	}
	fmt.Fprintln(out, "签名新版已通过监督器就绪核对；保持原项目暂停。")
	// The signed helper remains the actual supervisor for the successor.
	return superviseManagedLoop(ctx, c.SupervisorConfig, pendingPath, launch, next, expected)
}
