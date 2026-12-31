package gitops

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Deliberately bounded static literal imports; this is a hint, not a complete
// language dependency graph, and never grants the referenced target.
var relativeImport = regexp.MustCompile(`(?m)(?:\bfrom\s+|\bimport\s*[(]?\s*|\brequire\s*\(\s*)["'](\.{1,2}/[^"'\r\n]+)["']`)
var quotedGoImport = regexp.MustCompile(`"([^"\r\n]+)"`)

func (g *Client) scopeDependencies(ctx context.Context, repo string, base OID, tree map[string]scopeTreeEntry, selected map[string]bool, complete *bool, addWarning func(string, string, string)) {
	files := []string{}
	for name := range selected {
		if _, ok := tree[name]; !ok || ScopeSensitivePath(name) {
			continue
		}
		switch path.Ext(name) {
		case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".go":
			files = append(files, name)
		}
	}
	sort.Strings(files)
	if len(files) > 50 {
		files = files[:50]
		*complete = false
	}
	include := map[string]bool{}
	for _, name := range files {
		include[name] = true
	}
	if _, ok := tree["go.mod"]; ok {
		include["go.mod"] = true
	}
	content := map[string]string{}
	err := (SourceReader{Git: g}).Read(ctx, repo, base, func(name string) bool { return include[name] && !ScopeSensitivePath(name) }, func(name, text string) error { content[name] = text; return nil })
	if err != nil {
		*complete = false
		return
	}
	module := ""
	for _, line := range strings.Split(content["go.mod"], "\n") {
		if words := strings.Fields(line); len(words) == 2 && words[0] == "module" {
			module = strings.Trim(words[1], "'\"")
			break
		}
	}
	for _, name := range files {
		text := content[name]
		if strings.ContainsRune(text, 0) {
			continue
		}
		targets := map[string]bool{}
		for _, m := range relativeImport.FindAllStringSubmatch(text, 100) {
			candidate := path.Clean(path.Join(path.Dir(name), m[1]))
			if candidate == ".." || strings.HasPrefix(candidate, "../") {
				continue
			}
			if ScopeSensitivePath(candidate) {
				continue
			}
			// Resolve exact file, extensionless import or index module without opening
			// the referenced file; no user-supplied import is executed.
			for _, suffix := range []string{"", ".ts", ".tsx", ".js", ".jsx", ".mjs", "/index.ts", "/index.js"} {
				target := candidate + suffix
				if _, ok := tree[target]; ok && !knownLinkAncestor(target, tree) {
					targets[target] = true
					break
				}
			}
		}
		if path.Ext(name) == ".go" && module != "" {
			for _, m := range quotedGoImport.FindAllStringSubmatch(text, 100) {
				if !strings.HasPrefix(m[1], module+"/") {
					continue
				}
				target := strings.TrimPrefix(m[1], module+"/")
				if !ScopeSensitivePath(target) {
					for n, v := range tree {
						if strings.HasPrefix(n, target+"/") && path.Dir(n) == target && v.mode == "100644" && path.Ext(n) == ".go" {
							targets[target+"/"] = true
							break
						}
					}
				}
			}
		}
		cross := []string{}
		for target := range targets {
			if moduleOf(strings.TrimSuffix(target, "/")) != moduleOf(name) {
				cross = append(cross, target)
			}
		}
		sort.Strings(cross)
		if len(cross) > 0 {
			if len(cross) > 8 {
				cross = cross[:8]
				*complete = false
			}
			addWarning("cross_module_dependency", name, "静态跨模块引用："+strings.Join(cross, "、")+"；引用不等于写权限")
		}
	}
}
