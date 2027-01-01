package selfupdate

import (
	"context"
	"coordica/internal/domain"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"
)

func verifyParentArgs(args []string, target, data string, serve []string) bool {
	f := flag.NewFlagSet("original supervisor", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	t := f.String("target", "", "")
	d := f.String("data", "", "")
	role := f.String("role", "serve", "")
	if f.Parse(args) != nil || *role != "serve" || !filepath.IsAbs(*t) || !filepath.IsAbs(*d) {
		return false
	}
	return strings.EqualFold(filepath.Clean(*t), target) && strings.EqualFold(filepath.Clean(*d), data) && slices.Equal(f.Args(), serve)
}
func liveOwnerProbe(ctx context.Context, pid uint32, addr, token string, source Build, projectID string, projectVersion int64, data string) error {
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "0" || token == "" {
		return errors.New("maintenance requires explicit IPv4 loopback console and original Owner identity")
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	t := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(c context.Context, network, address string) (net.Conn, error) {
		if address != addr {
			return nil, errors.New("maintenance endpoint changed")
		}
		conn, e := dialer.DialContext(c, "tcp4", addr)
		if e != nil {
			return nil, e
		}
		if e = exactLiveConnection(conn, pid); e != nil {
			conn.Close()
			return nil, e
		}
		return conn, nil
	}}
	defer t.CloseIdleConnections()
	client := http.Client{Transport: t, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/v1/local/update", nil)
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, e := client.Do(req)
	if e != nil {
		return errors.New("original Center Owner probe unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New("original Center did not confirm Owner access")
	}
	var status Status
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&status) != nil || !equalBuild(status.Build, source) {
		return errors.New("original Center runtime version differs")
	}
	state, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/v1/state", nil)
	if e != nil {
		return e
	}
	state.Header.Set("Authorization", "Bearer "+token)
	reply, e := client.Do(state)
	if e != nil {
		return errors.New("original project authority unavailable")
	}
	defer reply.Body.Close()
	var snapshot struct {
		Project *domain.Project `json:"project"`
	}
	if reply.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(reply.Body, 32<<20)).Decode(&snapshot) != nil || snapshot.Project == nil || !snapshot.Project.Paused || snapshot.Project.ID != projectID || snapshot.Project.Version != projectVersion {
		return errors.New("original live project authority differs")
	}
	connection, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/v1/system/connection", nil)
	if e != nil {
		return e
	}
	connection.Header.Set("Authorization", "Bearer "+token)
	result, e := client.Do(connection)
	if e != nil {
		return errors.New("original connection information unavailable")
	}
	defer result.Body.Close()
	var info struct {
		DataDir       string `json:"data_dir"`
		ConsoleListen string `json:"console_listen"`
		BuildCommit   string `json:"build_commit"`
	}
	if result.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(result.Body, 1<<20)).Decode(&info) != nil || !filepath.IsAbs(info.DataDir) || !strings.EqualFold(filepath.Clean(info.DataDir), data) || info.ConsoleListen != addr || info.BuildCommit != source.Commit {
		return errors.New("original owner connection identity differs")
	}
	return nil
}

// LegacySupervisor describes only non-sensitive trust and layout facts.
type LegacySupervisor struct {
	Commit string `json:"commit,omitempty"`
	Trust  string `json:"trust"`
	Layout string `json:"layout"`
}

type supervisorRecipe struct {
	commit, commitTime, sha string
	moduleVersion           string
	size                    int64
}

// Maintenance accepts only reviewed reproducible Windows amd64 binaries.
// Historical release manifests authenticate the app, not the independent
// supervisor. Go metadata is corroboration, never the trust anchor.
// Built twice from independent clean checkout directories with Go 1.27.2,
// GOOS=windows GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0,
// go build -buildvcs=true -trimpath ./cmd/coordica-updater.
var legacySupervisorRecipes = []supervisorRecipe{
	{"2a74b21514047580b017beaeebfd056a0844846c", "2026-12-31T04:42:04Z", "4585e523f69f3c8bd869cb699eb2f0d12838fd40d12621664928292126305cb2", "v0.2.5-dev.0.20261231044204-2a74b2151404", 8473600},
	{"76144688cb462044c5f3c3b410e4734a048faf69", "2027-01-01T05:05:07Z", "a28d8363f0efe071f8f3a402ef512aa2a4e4c8778e0fd9b7fd21c2ad0f74dfc5", "", 8529408},
	{"7afa754c3b20220d26e979e44f0b4b269477d544", "2027-01-01T09:37:12Z", "c4903fae772583d20cb228ac9cf74c0abaed2814f86b24e61ddbe39770a75c2c", "", 8530432},
	// A second independently reproduced byte-exact history of the same
	// 2a74 source tree. A detached depth-one --no-tags checkout changes Go's
	// module pseudo-version; both original pins must remain valid. The
	// metadata only selects the recipe, and full size/SHA256 remain mandatory.
	{"2a74b21514047580b017beaeebfd056a0844846c", "2026-12-31T04:42:04Z", "57ad5753fa9f979532e4ae7d377b66c1e7d77732899425b04eb843b1b4a6dae6", "v0.0.0-20261231044204-2a74b2151404", 8473600},
}

type maintenanceLaunchError struct{ code string }

func (e maintenanceLaunchError) Error() string { return e.code }
func launchError(code string) error            { return maintenanceLaunchError{code} }
func legacyLaunchIssue(err error) (string, string, string) {
	var v maintenanceLaunchError
	if !errors.As(err, &v) {
		return "legacy_launch_binding_unavailable", "无法核对旧版实际运行进程。", "保留原进程；核对原监督启动及本机所有权。"
	}
	switch v.code {
	case "legacy_child_identity_unverified":
		return v.code, "旧应用的实际进程身份或启动顺序无法核对。", "保持旧应用与监督器运行；核对原正式应用。"
	case "legacy_parent_identity_unverified":
		return v.code, "实际父进程不属于可核对的原专用监督器。", "保持原进程运行；核对原 coordica-updater.exe 父子关系，不使用其他启动器替代。"
	case "legacy_supervisor_path_unverified":
		return v.code, "原监督器的安装位置无法安全核对。", "允许原监督器与应用分目录；须为独立绝对路径的普通文件，不能在原数据目录或链接路径中。"
	case "legacy_supervisor_build_unknown":
		return v.code, "原监督器构建不在本次受信兼容清单内。", "保持旧进程和数据不变；等待正式签名兼容路径，不依据构建标签放行。"
	case "legacy_supervisor_digest_mismatch":
		return v.code, "原监督器声明的构建已知，但二进制未匹配维护者复现的受信制品。", "保持原进程运行；不提交私有路径、环境或凭据，不强行覆盖。"
	case "legacy_supervisor_arguments_mismatch":
		return v.code, "原监督器或应用的实际启动参数与维护参数不一致。", "保持原进程运行；在本机按原参数及顺序核对目标、数据、角色和其余参数。"
	case "legacy_process_not_live":
		return v.code, "原父子进程已退出或存活状态无法确认。", "仅在原父子进程实际仍运行时重新预检。"
	default:
		return "legacy_launch_binding_unavailable", "无法核对旧版实际运行进程。", "使用原监督方式；不修改原数据。"
	}
}

// Verify metadata and the whole executable on the same open file. An
// independent SHA-256 pin must match a specifically allowed source pair.
type supervisorImage interface {
	io.Reader
	io.ReaderAt
}

func verifyOriginalSupervisorBuild(image supervisorImage, source Build) (supervisorRecipe, error) {
	info, e := buildinfo.Read(image)
	if e != nil {
		return supervisorRecipe{}, launchError("legacy_supervisor_build_unknown")
	}
	recipe, e := selectSupervisorRecipe(info, source)
	if e != nil {
		return supervisorRecipe{}, e
	}
	if e = verifyPinnedSupervisorBytes(image, recipe); e != nil {
		return supervisorRecipe{}, e
	}
	return recipe, nil
}
func selectSupervisorRecipe(info *debug.BuildInfo, source Build) (supervisorRecipe, error) {
	if info == nil || info.Path != "coordica/cmd/coordica-updater" || info.Main.Path != "coordica" {
		return supervisorRecipe{}, launchError("legacy_supervisor_build_unknown")
	}
	values := map[string]string{}
	for _, v := range info.Settings {
		values[v.Key] = v.Value
	}
	var recipe supervisorRecipe
	knownRevision := false
	revision := values["vcs.revision"]
	// The historical pair is permitted only with P3.2; same-build
	// dedicated updaters remain supported for P3.2/P3.4.
	if revision != source.Commit && !(revision == legacySupervisorRecipes[0].commit && source.Commit == legacySupervisorRecipes[1].commit) {
		return supervisorRecipe{}, launchError("legacy_supervisor_build_unknown")
	}
	for _, v := range legacySupervisorRecipes {
		if v.commit != revision {
			continue
		}
		knownRevision = true
		if v.moduleVersion == "" || v.moduleVersion == info.Main.Version {
			recipe = v
			break
		}
	}
	if !knownRevision {
		return supervisorRecipe{}, launchError("legacy_supervisor_build_unknown")
	}
	if recipe.commit == "" {
		return supervisorRecipe{}, launchError("legacy_supervisor_digest_mismatch")
	}

	if info.GoVersion != "go1.27.2" || values["vcs.time"] != recipe.commitTime || values["vcs.modified"] != "false" || values["GOOS"]+"-"+values["GOARCH"] != "windows-amd64" || source.Platform != "windows-amd64" || values["GOAMD64"] != "v1" || values["CGO_ENABLED"] != "0" || values["-trimpath"] != "true" {
		return supervisorRecipe{}, launchError("legacy_supervisor_digest_mismatch")
	}
	return recipe, nil
}
func verifyPinnedSupervisorBytes(image io.Reader, recipe supervisorRecipe) error {
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(image, recipe.size+1))
	if e != nil || n != recipe.size || hex.EncodeToString(h.Sum(nil)) != recipe.sha {
		return launchError("legacy_supervisor_digest_mismatch")
	}
	return nil
}

func supervisorConfirmationBinding(path, digest string, pid uint32, parentTime, childTime int64, argv []string) string {
	raw, _ := json.Marshal(struct {
		Path, Digest          string
		PID                   uint32
		ParentTime, ChildTime int64
		Args                  []string
	}{path, digest, pid, parentTime, childTime, argv})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
