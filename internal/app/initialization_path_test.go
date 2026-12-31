package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"coordica/internal/gitops"
)

func TestInitializationSnapshotChineseSpacesAndLongPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "中文 项目 目录")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	rel := "模块 带空格/" + strings.Repeat("a", 90) + "/" + strings.Repeat("b", 90) + "/" + strings.Repeat("c", 60) + "/README.md"
	snap := gitops.AnalysisSnapshot{SHA: strings.Repeat("a", 40), Files: []gitops.SourceFile{{Path: rel, Text: "fixture only"}}}
	if err := materializeAnalysis(dir, snap); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "source", filepath.FromSlash(rel)))
	if err != nil || string(raw) != "fixture only" {
		t.Fatal(err, string(raw))
	}
	// Windows native ACL and path semantics run only on Windows CI.
}
