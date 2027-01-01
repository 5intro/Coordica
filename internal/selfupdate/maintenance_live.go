package selfupdate

import (
	"context"
	"coordica/internal/domain"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"path/filepath"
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

// Historical manifests sign the installed app, not necessarily the separate
// updater. This check corroborates the original supervisor build provenance;
// authority still requires its actual parent PID, exact launch args, original
// signed child, positive stop and exclusive original installation lease.
func verifyOriginalSupervisorBuild(path string, source Build) bool {
	info, e := buildinfo.ReadFile(path)
	if e != nil || info.Path != "coordica/cmd/coordica-updater" || info.Main.Path != "coordica" {
		return false
	}
	values := map[string]string{}
	for _, v := range info.Settings {
		values[v.Key] = v.Value
	}
	t, e := time.Parse(time.RFC3339, values["vcs.time"])
	return e == nil && t.Equal(source.Time) && values["vcs.revision"] == source.Commit && values["vcs.modified"] == "false" && values["GOOS"]+"-"+values["GOARCH"] == source.Platform
}
