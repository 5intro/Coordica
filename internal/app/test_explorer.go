package app

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/networkconfig"
	"coordica/internal/store"
	"coordica/internal/testreport"
)

func testSourceLanguage(name string) string {
	base := strings.ToLower(path.Base(name))
	switch {
	case strings.HasSuffix(base, "_test.go"):
		return "go"
	case strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py"), strings.HasSuffix(base, "_test.py"):
		return "python"
	}
	for _, ext := range []string{"js", "jsx", "ts", "tsx", "mjs", "cjs", "mts", "cts"} {
		if strings.HasSuffix(base, ".test."+ext) || strings.HasSuffix(base, ".spec."+ext) ||
			strings.HasSuffix(base, "."+ext) && strings.Contains("/"+name, "/__tests__/") {
			return "javascript"
		}
	}
	return ""
}

func testSourceAllowed(scope *gitops.Scope, name string) bool {
	return len(name) <= 1024 && gitops.ValidatePath(name) == nil && !gitops.ScopeSensitivePath(name) &&
		scope.Check([]string{name}).Allowed && !strings.ContainsAny(name, "\r\n\t")
}

func (c TestCatalog) sourceContext(ctx context.Context, a Actor, commit string) (gitops.SourceReader, string, gitops.OID, *gitops.Scope, error) {
	var reader gitops.SourceReader
	if err := owner(a); err != nil {
		return reader, "", "", nil, err
	}
	p, err := c.Service.Project(ctx)
	if err != nil {
		return reader, "", "", nil, err
	}
	oid, err := gitops.ParseOID(commit)
	if err != nil {
		return reader, "", "", nil, domain.Fail("invalid_input", "请选择完整固定提交，不读取工作区当前文件")
	}
	scope, err := gitops.NewScope([]string{"**"}, p.ProtectedPaths)
	if err != nil {
		return reader, "", "", nil, err
	}
	g, ok := c.Service.Source.(*gitops.Client)
	if !ok {
		g = gitops.New("git")
	}
	return gitops.SourceReader{Git: g}, filepath.Join(c.Service.Dir, "repository"), oid, scope, nil
}

func (c TestCatalog) SourceIndex(ctx context.Context, a Actor, commit string) (domain.TestSourceIndex, error) {
	out := domain.TestSourceIndex{Commit: commit, Entries: []domain.TestSourceEntry{}}
	reader, repo, oid, scope, err := c.sourceContext(ctx, a, commit)
	if err != nil {
		return out, err
	}
	out.Commit = string(oid)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	modules := map[string]string{}
	files := map[string]string{}
	out.OmittedFiles, err = reader.ReadTestSources(ctx, repo, oid, func(name string) bool {
		return testSourceAllowed(scope, name) && (testSourceLanguage(name) != "" || path.Base(name) == "go.mod")
	}, func(name, text string) error {
		if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return nil
		}
		if path.Base(name) == "go.mod" {
			modules[path.Dir(name)] = goModule(text)
		} else {
			files[name] = text
		}
		return nil
	})
	if err != nil {
		return out, domain.Fail("source_unavailable", "中心尚无可核验的固定源码，或源码清单超出读取限制；旧节点仍可继续执行")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		source := files[name]
		lang := testSourceLanguage(name)
		entries := []domain.TestSourceEntry{}
		if lang == "go" {
			entries = discoverGoCases(name, source, modules)
		}
		if len(entries) == 0 {
			entries = append(entries, domain.TestSourceEntry{ID: Hash(name), Name: path.Base(name), Path: name, Language: lang, Kind: "file", State: "unreported", Line: 1, EndLine: 1})
		}
		remaining := 2500 - len(out.Entries)
		if len(entries) > remaining {
			out.Entries = append(out.Entries, entries[:remaining]...)
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, entries...)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	if len(out.Entries) > 2500 {
		out.Entries = out.Entries[:2500]
		out.Truncated = true
	}
	// Reuse the read-only, already authorized execution projection. Only exact
	// fixed SHA and complete structured reports can provide observed case facts.
	var records []domain.TestExecution
	attempts := map[string]domain.TestSourceEvidence{}
	err = c.Service.DB.View(ctx, func(tx *store.Tx) error {
		runs, err := store.TestSourceRuns(tx, out.Commit)
		if err != nil {
			return err
		}
		for _, run := range runs {
			if record, ok := runTestExecution(run); ok {
				records = append(records, record)
				var pin sourceCasePin
				if err := tx.Get("test_source_case_pin", run.TaskID, &pin); err != nil {
					if !errors.Is(err, domain.ErrNotFound) {
						return err
					}
				} else if pin.Commit == out.Commit && pin.CaseID != "" {
					if _, seen := attempts[pin.CaseID]; !seen {
						state := "unreported"
						if len(record.Checks) == 1 && record.Checks[0].Name == pin.CheckName {
							check := record.Checks[0]
							state = testreport.GoCase(check.Output, pin.ExternalID)
							if state == "passed" && (record.Result != "passed" || !check.Passed || check.ExitCode != 0) {
								state = "incomplete_suite"
							}
						}
						attempts[pin.CaseID] = domain.TestSourceEvidence{ExecutionID: record.ID, CompletedAt: record.CompletedAt, TaskID: record.TaskID, NodeID: record.NodeID, CheckName: pin.CheckName, State: state}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	attachSourceResults(&out, records, files)
	for i := range out.Entries {
		e := &out.Entries[i]
		if attempt, ok := attempts[e.ID]; ok && attempt.CompletedAt != nil && (e.Evidence == nil || e.Evidence.CompletedAt == nil || !attempt.CompletedAt.Before(*e.Evidence.CompletedAt)) {
			e.State = attempt.State
			e.Evidence = &attempt
		}
	}
	return out, nil
}

func goModule(text string) string {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "module" && !strings.ContainsAny(f[1], "\"'`\\#") {
			return f[1]
		}
	}
	return ""
}
func goPackage(name string, modules map[string]string) string {
	dir := path.Dir(name)
	root := dir
	for {
		if mod, ok := modules[root]; ok {
			if mod == "" {
				return ""
			}
			if dir == root {
				return mod
			}
			if root == "." {
				return mod + "/" + dir
			}
			return mod + "/" + strings.TrimPrefix(dir, root+"/")
		}
		if root == "." {
			return ""
		}
		root = path.Dir(root)
	}
}
func discoverGoCases(name, source string, modules map[string]string) []domain.TestSourceEntry {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, source, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	pkg := goPackage(name, modules)
	testingImports := map[string]bool{}
	for _, imp := range f.Imports {
		if imp.Path.Value != `"testing"` && imp.Path.Value != "`testing`" {
			continue
		}
		alias := "testing"
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		testingImports[alias] = true
	}
	var out []domain.TestSourceEntry
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Name.Name == "TestMain" {
			continue
		}
		suffix := strings.TrimPrefix(fn.Name.Name, "Test")
		if suffix != "" && unicode.IsLower([]rune(suffix)[0]) {
			continue
		}
		if fn.Type.Params == nil || len(fn.Type.Params.List) != 1 || len(fn.Type.Params.List[0].Names) > 1 || fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
			continue
		}
		p, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		sel, ok := p.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "T" {
			continue
		}
		pkgIdent, ok := sel.X.(*ast.Ident)
		if !ok || !testingImports[pkgIdent.Name] {
			continue
		}
		external := ""
		if pkg != "" {
			external = pkg + "#" + fn.Name.Name
		}
		out = append(out, domain.TestSourceEntry{ID: Hash(name + "\x00" + fn.Name.Name), Name: fn.Name.Name, Path: name, Language: "go", Kind: "go_test", Line: fset.Position(fn.Pos()).Line, EndLine: fset.Position(fn.End()).Line, ExternalID: external, State: "unrun"})
	}
	return out
}
func attachSourceResults(out *domain.TestSourceIndex, records []domain.TestExecution, files map[string]string) {
	// Multiple declarations (e.g. mutually exclusive build tags) cannot be
	// identified by a shared package#test alone.
	counts := map[string]int{}
	for _, e := range out.Entries {
		if e.ExternalID != "" {
			counts[e.ExternalID]++
		}
	}
	latest := map[string]domain.TestSourceEvidence{}
	reported := map[string]domain.TestSourceEntry{}
	scanned := 0
	for _, r := range records {
		if r.Commit != out.Commit || r.CompletedAt == nil || (r.Execution != "succeeded" && r.Execution != "failed") ||
			r.RunID == "" || (r.Source != "suite" && r.Source != "candidate_validation" && r.Source != "run") {
			continue
		}
		scanned++
		if scanned > 100 {
			break
		}
		for _, check := range r.Checks {
			junit := testreport.JUnitCases(check.Output)
			seenInCheck := map[string]int{}
			for _, item := range junit {
				seenInCheck[item.File+"\x00"+item.Class+"\x00"+item.Name]++
			}
			for _, item := range junit {
				name := item.File
				// Only exact source identity, never a guessed absolute/suffix path.
				if name != "" {
					if _, ok := files[name]; !ok {
						continue
					}
				}
				if name == "" {
					continue
				} // pathless reports remain in execution history
				id := Hash(name + "\x00" + item.Class + "\x00" + item.Name)
				if _, ok := reported[id]; ok {
					continue
				}
				if len(reported) >= 2500 {
					out.Truncated = true
					break
				}
				state := item.State
				if seenInCheck[item.File+"\x00"+item.Class+"\x00"+item.Name] > 1 {
					state = "unreported"
				}
				if state == "passed" && (r.Result != "passed" || !check.Passed || check.ExitCode != 0) {
					state = "incomplete_suite"
				}
				line := item.Line
				if line < 1 || line > strings.Count(files[name], "\n")+1 {
					line = 1
				}
				safeName := chatPaths.ReplaceAllString(chatSecrets.ReplaceAllString(networkconfig.Redact(item.Name), "[redacted]"), "[redacted]")
				external := ""
				candidateID := item.Class + "#" + item.Name
				if len(candidateID) <= 1024 && strings.Count(candidateID, "#") == 1 && chatSecrets.ReplaceAllString(networkconfig.Redact(candidateID), "[redacted]") == candidateID && chatPaths.ReplaceAllString(candidateID, "[redacted]") == candidateID {
					external = candidateID
				}
				reported[id] = domain.TestSourceEntry{ID: id, Name: safeName, ExternalID: external, Path: name,
					Language: testSourceLanguage(name), Kind: "reported_case", Line: line, EndLine: line, State: state,
					Evidence: &domain.TestSourceEvidence{ExecutionID: r.ID, CompletedAt: r.CompletedAt, TaskID: r.TaskID, NodeID: r.NodeID, CheckName: check.Name, State: state}}
			}
			for id, state := range testreport.GoCases(check.Output) {
				if counts[id] != 1 {
					continue
				}
				if _, ok := latest[id]; ok {
					continue
				}
				if state == "passed" && (r.Result != "passed" || !check.Passed || check.ExitCode != 0) {
					state = "incomplete_suite"
				}
				latest[id] = domain.TestSourceEvidence{ExecutionID: r.ID, CompletedAt: r.CompletedAt, TaskID: r.TaskID, NodeID: r.NodeID, CheckName: check.Name, State: state}
			}
		}
	}
	for i := range out.Entries {
		e := &out.Entries[i]
		if result, ok := latest[e.ExternalID]; ok {
			e.State = result.State
			e.Evidence = &result
		}
	}
	reportedFiles := map[string]bool{}
	for _, e := range reported {
		reportedFiles[e.Path] = true
	}
	filtered := out.Entries[:0]
	for _, e := range out.Entries {
		if e.Kind != "file" || !reportedFiles[e.Path] {
			filtered = append(filtered, e)
		}
	}
	out.Entries = filtered
	for _, e := range reported {
		out.Entries = append(out.Entries, e)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.ID < b.ID
	})
	if len(out.Entries) > 2500 {
		out.Entries = out.Entries[:2500]
		out.Truncated = true
	}
}

func (c TestCatalog) SourceFile(ctx context.Context, a Actor, commit, name string) (domain.TestSourceFile, error) {
	out := domain.TestSourceFile{Commit: commit, Path: name, Language: testSourceLanguage(name)}
	reader, repo, oid, scope, err := c.sourceContext(ctx, a, commit)
	if err != nil {
		return out, err
	}
	if out.Language == "" || !testSourceAllowed(scope, name) {
		return out, domain.Fail("forbidden", "只能查看固定提交中非受保护的测试源码")
	}
	out.Commit = string(oid)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	found := false
	_, err = reader.ReadTestSources(ctx, repo, oid, func(p string) bool { return p == name }, func(_, source string) error {
		if !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
			return nil
		}
		found = true
		out.Digest = Hash(source)
		// Preserve line locations for code review; redact recognizable secrets
		// and local paths without presenting the result as the raw blob.
		lines := strings.Split(networkconfig.Redact(source), "\n")
		privateKey := false
		for i, line := range lines {
			if strings.Contains(line, "-----BEGIN ") && strings.Contains(line, "PRIVATE KEY-----") {
				privateKey = true
			}
			if privateKey {
				lines[i] = "[redacted]"
				if strings.Contains(line, "-----END ") && strings.Contains(line, "PRIVATE KEY-----") {
					privateKey = false
				}
				continue
			}
			lines[i] = chatPaths.ReplaceAllString(chatSecrets.ReplaceAllString(line, "[redacted]"), "[local path redacted]")
		}
		out.Text = strings.Join(lines, "\n")
		out.Redacted = out.Text != source
		return nil
	})
	if err != nil || !found {
		return out, domain.Fail("source_unavailable", "固定源码不存在、不是普通文本文件或超过读取限制")
	}
	return out, nil
}
