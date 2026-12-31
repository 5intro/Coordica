package gitops

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
)

type ScopeImpactWarning struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}
type ScopePreview struct {
	Paths        []string             `json:"paths"`
	Warnings     []ScopeImpactWarning `json:"warnings"`
	BlockedPaths []string             `json:"blocked_paths"`
	Complete     bool                 `json:"complete"`
	BaseCommit   string               `json:"base_commit"`
}
type scopeTreeEntry struct{ mode, oid, path string }

// ScopeSensitivePath excludes credential/private material from preview and
// preservation. Generated contracts and ordinary project docs may be listed
// as path metadata; credentials/links are never read or copied.
func ScopeSensitivePath(name string) bool {
	lower := strings.ToLower(name)
	for _, part := range strings.Split(lower, "/") {
		switch part {
		case ".git", ".ssh", ".aws", ".codex", ".agents", ".cache", "node_modules":
			return true
		}
		if strings.HasPrefix(part, ".env") || strings.HasPrefix(part, ".coordica") {
			return true
		}
	}
	base := path.Base(lower)
	switch base {
	case "credentials.json", "credentials.toml", "runner.json", "host.json", "interaction.json", "auth.json", "token.txt", "token.json", "github-token.txt", ".npmrc", ".netrc", ".pypirc", "id_rsa", "id_ed25519":
		return true
	}
	for _, suffix := range []string{".key", ".pem", ".pfx", ".p12", ".token", ".db", ".sqlite", ".sqlite3"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return strings.HasPrefix(base, "secrets.") || strings.HasPrefix(base, "credential.")
}

func (g *Client) scopeTree(ctx context.Context, repo string, commit OID) (map[string]scopeTreeEntry, error) {
	if err := validIDs(commit); err != nil {
		return nil, err
	}
	if err := g.guardRepo(ctx, repo); err != nil {
		return nil, err
	}
	if err := g.RequireCommit(ctx, repo, commit); err != nil {
		return nil, err
	}
	out, err := readSourceManifest(ctx, g, repo, commit)
	if err != nil {
		return nil, err
	}
	entries := map[string]scopeTreeEntry{}
	for _, record := range strings.Split(string(out), "\x00") {
		if record == "" {
			continue
		}
		header, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 4 || ValidatePath(name) != nil {
			return nil, ErrUnsupportedObject
		}
		if len(entries) >= 20000 {
			return nil, ErrOutputLimit
		}
		entries[name] = scopeTreeEntry{mode: fields[0], oid: fields[2], path: name}
	}
	return entries, nil
}

func moduleOf(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) < 2 {
		return "(root)"
	}
	switch parts[0] {
	case "internal", "apps", "packages", "services":
		return strings.Join(parts[:2], "/")
	case "web":
		if len(parts) > 3 && parts[1] == "src" {
			return strings.Join(parts[:3], "/")
		}
	}
	return parts[0]
}
func pathImpact(name string) string {
	name = strings.ToLower(name)
	p := path.Base(name)
	for _, part := range strings.Split(name, "/") {
		if part == "migrations" || part == "migration" {
			return "shared_migration"
		}
		if part == "contracts" || part == "schemas" || part == "api" {
			return "shared_contract"
		}
	}
	switch {
	case strings.Contains(p, "route") || p == "server.go" || p == "server.ts":
		return "shared_route"
	case strings.Contains(p, "schema") || strings.Contains(p, "contract") || strings.HasSuffix(p, ".generated.ts"):
		return "shared_contract"
	}
	return ""
}
func knownLinkAncestor(name string, entries map[string]scopeTreeEntry) bool {
	for p := name; p != "." && p != "/"; p = path.Dir(p) {
		if v, ok := entries[p]; ok && v.mode != "100644" && v.mode != "100755" {
			return true
		}
	}
	return false
}
func fileAncestor(name string, entries map[string]scopeTreeEntry) bool {
	for p := path.Dir(name); p != "." && p != "/"; p = path.Dir(p) {
		if _, ok := entries[p]; ok {
			return true
		}
	}
	return false
}

// PreviewScope is an immutable advisory path preview, never an authorization
// decision. It neither executes check commands nor follows links. A legitimate
// future literal file can be pre-authorized even if absent from the commit.
func (g *Client) PreviewScope(ctx context.Context, repo string, base OID, paths, protected []string) (ScopePreview, error) {
	out := ScopePreview{Paths: []string{}, Warnings: []ScopeImpactWarning{}, BlockedPaths: []string{}, Complete: true, BaseCommit: string(base)}
	tree, err := g.scopeTree(ctx, repo, base)
	if err != nil {
		return out, err
	}
	selected := map[string]bool{}
	warnSeen := map[string]bool{}
	addWarning := func(kind, p, detail string) {
		key := kind + "\x00" + p
		if warnSeen[key] {
			return
		}
		warnSeen[key] = true
		if len(out.Warnings) >= 300 {
			out.Complete = false
			return
		}
		out.Warnings = append(out.Warnings, ScopeImpactWarning{kind, p, detail})
	}
	block := func(p, kind, detail string) {
		out.BlockedPaths = append(out.BlockedPaths, p)
		addWarning(kind, p, detail)
	}
	names := make([]string, 0, len(tree))
	for name := range tree {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		literal := strings.TrimSuffix(strings.TrimSuffix(p, "/**"), "/")
		if strings.ContainsAny(literal, "*?[") {
			block(p, "syntax", "请填写具体相对路径或已授权目录/**")
			continue
		}
		s, err := NewScope([]string{p}, protected)
		if err != nil {
			block(p, "syntax", "路径语法无效")
			continue
		}
		if ScopeSensitivePath(strings.TrimSuffix(strings.TrimSuffix(p, "/**"), "/")) {
			block(p, "sensitive", "敏感路径不预览内容或保全")
			continue
		}
		modules := map[string]bool{}
		matched := false
		for _, name := range names {
			result := s.Check([]string{name})
			if !result.Allowed {
				continue
			}
			matched = true
			if ScopeSensitivePath(name) {
				addWarning("sensitive_omitted", p, "范围中存在敏感或私有路径，已排除")
				out.Complete = false
				continue
			}
			if len(result.Protected) > 0 {
				block(p, "protected", "匹配受保护路径；不能作为普通范围授权")
				continue
			}
			if knownLinkAncestor(name, tree) {
				block(p, "link", "匹配链接或子模块；不得读取或写入")
				continue
			}
			if len(selected) >= 1000 {
				out.Complete = false
				continue
			}
			selected[name] = true
			modules[moduleOf(name)] = true
			if kind := pathImpact(name); kind != "" {
				addWarning(kind, name, "共享接口/路由/迁移可能与其他任务冲突；需协调")
			}
		}
		if len(modules) > 1 {
			addWarning("cross_module", p, fmt.Sprintf("一个路径模式匹配 %d 个模块；请核对归属", len(modules)))
		}
		if matched {
			continue
		}
		if strings.ContainsAny(p, "*?[") || strings.HasSuffix(p, "/") {
			addWarning("empty_pattern", p, "未匹配已存在文件；目录模式不能证明未来范围")
			continue
		}
		result := s.Check([]string{p})
		if len(result.Protected) > 0 {
			block(p, "protected", "新文件路径受保护")
			continue
		}
		if knownLinkAncestor(p, tree) || fileAncestor(p, tree) {
			block(p, "link", "目标父路径为链接或文件，不可创建")
			continue
		}
		existingDir := false
		for _, name := range names {
			if strings.HasPrefix(name, p+"/") {
				existingDir = true
				break
			}
		}
		if existingDir {
			addWarning("directory_literal", p, "该字面值为目录；如需目录文件请使用明确路径")
			continue
		}
		selected[p] = true
		addWarning("new_file", p, "当前提交不存在；合法字面路径可进入人工预授权")
		if kind := pathImpact(p); kind != "" {
			addWarning(kind, p, "新共享文件可能与其他任务冲突；需协调")
		}
	}
	g.scopeDependencies(ctx, repo, base, tree, selected, &out.Complete, addWarning)
	for name := range selected {
		out.Paths = append(out.Paths, name)
	}
	sort.Strings(out.Paths)
	sort.Strings(out.BlockedPaths)
	sort.Slice(out.Warnings, func(i, j int) bool {
		if out.Warnings[i].Path == out.Warnings[j].Path {
			return out.Warnings[i].Kind < out.Warnings[j].Kind
		}
		return out.Warnings[i].Path < out.Warnings[j].Path
	})
	return out, nil
}
