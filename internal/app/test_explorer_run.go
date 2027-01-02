package app

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/store"
)

// narrowGoCheck supports an intentionally small, verifiable subset of an
// existing registered check. No user-supplied executable, flags or shell.
// It cannot widen a package selector or reinterpret arbitrary scripts.
func narrowGoCheck(check domain.Check, file, name string) (domain.Check, bool) {
	base := strings.ToLower(path.Base(strings.ReplaceAll(check.Command, "\\", "/")))
	if (base != "go" && base != "go.exe") || len(check.Args) < 3 || check.Args[0] != "test" || check.Runtime != "" && check.Runtime != "go" {
		return domain.Check{}, false
	}
	if !regexp.MustCompile(`^Test[A-Za-z0-9_]+$`).MatchString(name) {
		return domain.Check{}, false
	}
	target := "./" + path.Dir(file)
	if target == "./." {
		target = "."
	}
	jsonFlag := false
	selector := ""
	args := []string{"test"}
	for _, arg := range check.Args[1:] {
		switch {
		case arg == "-json" && !jsonFlag:
			jsonFlag = true
			args = append(args, arg)
		case arg == "-count=1":
			args = append(args, arg)
		case strings.HasPrefix(arg, "-timeout="):
			if d, err := time.ParseDuration(strings.TrimPrefix(arg, "-timeout=")); err != nil || d <= 0 || d > time.Hour {
				return domain.Check{}, false
			}
			args = append(args, arg)
		case selector == "" && (arg == "./..." || arg == "." || arg == target):
			selector = arg
		default:
			return domain.Check{}, false
		}
	}
	if !jsonFlag || selector == "" || selector == "." && target != "." {
		return domain.Check{}, false
	}
	check.Args = append(args, "-run", "^"+regexp.QuoteMeta(name)+"$", target)
	return check, true
}

func (c TestCatalog) StartSourceCase(ctx context.Context, a Actor, key string, in domain.SourceCaseVerificationRequest) (json.RawMessage, error) {
	reader, repo, oid, scope, err := c.sourceContext(ctx, a, in.Commit)
	if err != nil {
		return nil, err
	}
	if !testSourceAllowed(scope, in.Path) || testSourceLanguage(in.Path) != "go" || !domain.ChatIdentifier.MatchString(in.SuiteID) || in.SuiteVersion < 1 {
		return nil, domain.Fail("invalid_input", "仅支持固定源码内的 Go 测试声明及已注册套件")
	}
	// Fetch exact source from the existing local object store only. Never run
	// discovery, project scripts, or an Agent to resolve a test selector.
	ctxRead, cancel := context.WithTimeout(ctx, 15*time.Second)
	var selected domain.TestSourceEntry
	nested := false
	_, err = reader.ReadTestSources(ctxRead, repo, oid, func(p string) bool {
		return testSourceAllowed(scope, p) && (p == in.Path || p != "go.mod" && path.Base(p) == "go.mod" && strings.HasPrefix(in.Path, path.Dir(p)+"/"))
	}, func(p, source string) error {
		if p != in.Path {
			nested = true
			return nil
		}
		for _, entry := range discoverGoCases(p, source, nil) {
			if entry.ID == in.CaseID {
				selected = entry
			}
		}
		return nil
	})
	cancel()
	if err != nil || nested || selected.ID == "" {
		return nil, domain.Fail("invalid_input", "未找到可核验的顶层 Go 测试，嵌套模块或动态选择器请使用原套件")
	}
	return c.Service.mutateWithCheck(ctx, a, key, "tests.source_case.run", in, func(tx *store.Tx) error { return baselineGate(tx, nil, false) }, func(tx *store.Tx) (any, error) {
		p, err := getProject(tx)
		if err != nil {
			return nil, err
		}
		currentScope, err := gitops.NewScope([]string{"**"}, p.ProtectedPaths)
		if err != nil || !testSourceAllowed(currentScope, in.Path) {
			return nil, domain.Fail("forbidden", "测试源码权限已变化")
		}
		var suite domain.TestSuite
		if err := tx.Get("test_suite", in.SuiteID, &suite); err != nil {
			return nil, err
		}
		if err := version(suite.Version, in.SuiteVersion); err != nil {
			return nil, err
		}
		if !suite.Enabled || !domain.TestPlatformAllowed(suite, runtime.GOOS) {
			return nil, domain.Fail("conflict", "套件不可在中心当前平台执行")
		}
		index := slices.IndexFunc(suite.Checks, func(v domain.Check) bool { return v.Name == in.CheckName })
		if index < 0 {
			return nil, domain.Fail("invalid_input", "检查不存在")
		}
		check, ok := narrowGoCheck(suite.Checks[index], in.Path, selected.Name)
		if !ok {
			return nil, domain.Fail("invalid_input", "原命令无法安全缩窄到该 Go 用例，请执行完整注册套件")
		}
		// Keep this diagnostic separate from the registered suite ID and all
		// requirement/merge pins. Passing a single case cannot satisfy a suite.
		diagnostic := domain.TestSuite{ID: "source_case_" + Hash(in.SuiteID + "\x00" + in.CheckName + "\x00" + in.CaseID)[:32], Version: suite.Version, Name: "单项诊断 · " + selected.Name,
			Description: "固定版本 Go 单项筛选；不替代完整套件、需求验收或合并门禁", Stage: "project", Enabled: true,
			Platforms: suite.Platforms, Checks: []domain.Check{check}, OutputPaths: suite.OutputPaths}
		budget := check.TimeoutSeconds + 60
		if budget > 3600 {
			budget = 3600
		}
		t, err := verificationTask(tx, c.Service, domain.VerificationRequest{Commit: in.Commit, BudgetSeconds: budget, MaxRunSeconds: budget, MaxRetries: 0}, diagnostic)
		if err != nil {
			return nil, err
		}
		taskScope, err := gitops.NewScope(t.AllowedPaths, p.ProtectedPaths)
		if err != nil || !taskScope.Check([]string{in.Path}).Allowed {
			return nil, domain.Fail("forbidden", "用例不在已确认项目范围内")
		}
		if err = tx.Put("task", t.ID, t); err != nil {
			return nil, err
		}
		return t, c.Service.audit(tx, a, "tests.source_case.requested", t.ID, in.SuiteID+":"+in.Commit)
	})
}
