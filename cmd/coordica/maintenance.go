package main

import (
	"context"
	"coordica/internal/localfile"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/runner"
	"coordica/internal/selfupdate"
	"coordica/internal/store"
)

// The operator supplies the actual original serve flags, not a reconstructed
// launch. Use the same production route selector and relay parser. Unknown
// flags are refused rather than silently changing the original configuration.
// Old command-line values may have been resolved relative to the old process's
// working directory, which is not encoded in its startup receipt. Refuse every
// explicit relative file value before any parser resolves it.
func validateMaintenanceFileArguments(args []string) error {
	flags := map[string]bool{"relay-config": true, "tls-cert": true, "tls-key": true, "git-auth-file": true, "github-token-file": true, "leader-tools-file": true, "leader-executable": true, "leader-tool-executable": true}
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			continue
		}
		name, value, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		if !flags[name] {
			continue
		}
		if !inline {
			if i+1 >= len(args) {
				return errors.New("original file-backed argument missing")
			}
			i++
			value = args[i]
		}
		if name == "leader-tool-executable" {
			_, path, ok := strings.Cut(value, "=")
			if !ok || path == "" {
				return errors.New("original tool executable argument invalid")
			}
			value = path
		}
		if value != "" && !filepath.IsAbs(value) {
			return errors.New("original file-backed argument is relative; cannot prove old working directory")
		}
	}
	return nil
}

func maintenanceIdentityPaths(data string, args []string) ([]string, string, error) {
	if e := validateMaintenanceFileArguments(args); e != nil {
		return nil, "", e
	}

	f := flag.NewFlagSet("original serve", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	addr := f.String("listen", "127.0.0.1:8080", "")
	console := f.String("console-listen", "127.0.0.1:8080", "")
	advertised := f.String("runner-url", "", "")
	cert := f.String("tls-cert", "", "")
	key := f.String("tls-key", "", "")
	relayFile := relayConfigFlag(f)
	auth := f.String("git-auth-file", "", "")
	github := f.String("github-token-file", "", "")
	leader := f.String("leader-tools-file", "", "")
	f.String("git-auth-remote", "", "")
	f.String("github-repository", "", "")
	f.String("leader-executable", "", "")
	executables := executableFlags{}
	f.Var(&executables, "leader-tool-executable", "")
	f.String("local-runner-console", "http://127.0.0.1:8081", "")
	f.Bool("local-development", true, "")
	f.Bool("codex-pilot-routing", false, "")
	if f.Parse(args) != nil || f.NArg() != 0 {
		return nil, "", errors.New("unsupported original serve flags; use exact existing supported supervised launch")
	}
	route := centerRoute{runner: *addr, console: *console, advertised: *advertised, cert: *cert, key: *key}
	if e := route.configure(f, *relayFile, data, []string{*auth, *github}); e != nil {
		return nil, "", errors.New("original route configuration cannot be verified")
	}
	paths := []string{route.cert, route.key, *relayFile, *auth, *github, *leader}
	if route.via != nil {
		paths = append(paths, route.via.PrivatePaths()...)
	}
	return paths, route.console, nil
}
func maintenance(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("maintenance", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	target := f.String("target", "", "")
	data := f.String("data", "", "")
	manifest := f.String("manifest", "", "")
	sourceManifest := f.String("source-manifest", "", "")
	confirm := f.String("confirm", "", "")
	if f.Parse(args) != nil || *target == "" || *data == "" || *manifest == "" || *sourceManifest == "" {
		return errors.New("maintenance requires --target --data --manifest --source-manifest [--confirm digest] -- original serve flags")
	}
	for _, v := range []*string{target, data, manifest, sourceManifest} {
		path, e := filepath.Abs(*v)
		if e != nil {
			return errors.New("maintenance path cannot be resolved")
		}
		*v = path
	}
	original := f.Args()
	paths, console, e := maintenanceIdentityPaths(*data, original)
	if e != nil {
		return e
	}
	launch := append([]string{"serve", "--data", *data}, original...)
	open := func() (*app.Service, func(), error) {
		db, e := store.OpenReadOnly(ctx, filepath.Join(*data, "coordica.db"))
		if e != nil {
			return nil, nil, e
		}
		return app.New(db, *data), func() { _ = db.Close() }, nil
	}
	inspect := func(checkCtx context.Context) (selfupdate.OfflineStateProof, error) {
		var proof selfupdate.OfflineStateProof
		s, close, e := open()
		if e != nil {
			return proof, e
		}
		defer close()
		proof.Readiness, proof.StateDigest, proof.IdentityDigest, e = s.InspectOfflineMaintenance(checkCtx, paths...)
		if e != nil || !proof.Readiness.Ready {
			return proof, e
		}
		proof.LiveDigest, proof.ProjectID, proof.ProjectVersion, e = s.OfflineMaintenanceLiveAuthority(checkCtx)
		if e != nil {
			return proof, e
		}
		local := filepath.Join(*data, "local-agent")
		if _, e = os.Lstat(local); e == nil {
			if e = runner.OfflineStoppedDataReadiness(local); e != nil {
				proof.Readiness.Ready = false
				var blocked *domain.UpdateBlocked
				if errors.As(e, &blocked) {
					proof.Readiness.Blockers = append(proof.Readiness.Blockers, blocked.Readiness.Blockers...)
				} else {
					proof.Readiness.Blockers = append(proof.Readiness.Blockers, domain.UpdateIssue{Code: "runner_receipt_unverified", Kind: "runner", Message: "无法核对原本机 Runner 持久回执。", Impact: "可能仍有未交接执行。", Action: "恢复原节点与中心对账，保留原回执。"})
				}
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return proof, e
		}
		return proof, nil
	}
	return selfupdate.OfflineMaintenance(ctx, selfupdate.OfflineMaintenanceConfig{
		SupervisorConfig: selfupdate.SupervisorConfig{Target: *target, Data: *data, APIVersion: domain.APIVersion, Args: launch, Key: selfupdate.ConfiguredKey(), Stdout: os.Stdout, Stderr: os.Stderr},
		ManifestPath:     *manifest, SourceManifestPath: *sourceManifest, Confirm: *confirm, Inspect: inspect, LiveConsole: console, OwnerToken: func() (string, error) {
			path := filepath.Join(*data, "owner.token")
			info, e := os.Lstat(path)
			if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 256 || localfile.CheckPrivate(path) != nil {
				return "", errors.New("original Owner token unavailable")
			}
			f, e := os.Open(path)
			if e != nil {
				return "", e
			}
			defer f.Close()
			b, e := io.ReadAll(io.LimitReader(f, 257))
			if e != nil || len(b) > 256 {
				return "", errors.New("original Owner token unavailable")
			}
			return strings.TrimSpace(string(b)), nil
		},
		WriteWitness: func(checkCtx context.Context, source, target string, proof selfupdate.OfflineStateProof) error {
			s, close, e := open()
			if e != nil {
				return e
			}
			defer close()
			return s.WriteOfflineUpdateWitness(checkCtx, source, target, proof.StateDigest, proof.IdentityDigest, paths...)
		},
		ClearWitness: func(checkCtx context.Context, source string) error {
			s, close, e := open()
			if e != nil {
				return e
			}
			defer close()
			return s.VerifyUpdateWitness(checkCtx, source, true, paths...)
		},
	}, os.Stdout)
}
