package checkexec

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/process"
)

var runtimeVersions = map[string]*regexp.Regexp{
	"node":   regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+.][a-zA-Z0-9.-]+)?$`),
	"python": regexp.MustCompile(`^Python [0-9]+\.[0-9]+\.[0-9]+[a-zA-Z0-9.-]*$`),
	"go":     regexp.MustCompile(`^go version go[0-9]+\.[0-9]+(?:\.[0-9]+)?[a-zA-Z0-9.-]* [a-z0-9]+/[a-z0-9]+$`),
}

func runtimeVersion(ctx context.Context, dir string, c domain.Check, env []string) (string, bool, error) {
	args := []string{"--version"}
	if c.Runtime == "go" {
		args = []string{"version"}
	}
	probe, cancel := context.WithTimeout(ctx, min(5*time.Second, time.Duration(c.TimeoutSeconds)*time.Second))
	defer cancel()
	session, err := process.Start(probe, process.Spec{Executable: c.Command, Args: args, Dir: dir, Env: env, MaxLineBytes: 4096})
	if err != nil {
		if errors.Is(err, process.ErrTreeNotStopped) {
			return "", false, err
		}
		return "", true, errors.New("配置的运行时未能启动版本预检")
	}
	var version string
	if pattern := runtimeVersions[c.Runtime]; pattern != nil {
		for event := range session.Output() {
			line := strings.TrimSpace(string(event.Line))
			if len(line) <= 128 && pattern.MatchString(line) && version == "" {
				version = line
			}
		}
	}
	result, err := session.Wait()
	if err != nil || result.ExitCode != 0 || !result.TreeStopped || probe.Err() != nil || version == "" {
		if !result.TreeStopped {
			return "", false, process.ErrTreeNotStopped
		}
		return "", true, errors.New("运行时版本预检未通过；核对安装及实际执行环境")
	}
	return version, true, nil
}
