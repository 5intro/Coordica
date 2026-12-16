package domain

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestRequirementOriginalDecoding(t *testing.T) {
	for _, tc := range []struct {
		filename, content string
		accept            bool
	}{
		{"原文.MD", "\ufeff开头\r\n末尾  ", true},
		{"方案 1.txt", strings.Repeat("x", MaxRequirementOriginalBytes), true},
		{"方案.txt", strings.Repeat("x", MaxRequirementOriginalBytes+1), false},
		{"方案.txt", "", false},
		{"方案.txt", "\ufeff\n \t", false},
		{"方案.txt", "no\x00text", false},
		{"原文.txt", "\xff\xfe", false},
		{"原文.txt", "truncated\xe4\xb8", false},
		{"../plan.txt", "ok", false},
		{"a\\b.md", "ok", false},
		{"C:file.md", "ok", false},
		{"plan\nfile.md", "ok", false},
		{"plan\u202e.md", "ok", false},
		{".txt", "ok", false},
		{strings.Repeat("文", 85) + ".md", "ok", false},
		{"file.txt.zip", "ok", false},
	} {
		input := RequirementImport{Filename: tc.filename, ContentBase64: base64.StdEncoding.EncodeToString([]byte(tc.content))}
		raw, err := input.DecodeOriginal()
		if tc.accept != (err == nil) || tc.accept && !bytes.Equal(raw, []byte(tc.content)) {
			t.Errorf("%q (%d bytes): unexpected original or status: %v", tc.filename, len(tc.content), err)
		}
	}
	for _, malformed := range []string{"YQ==\n", "YR==", "[not base64]"} {
		if _, err := (RequirementImport{Filename: "plan.md", ContentBase64: malformed}).DecodeOriginal(); err == nil {
			t.Error("invalid file encoding accepted")
		}
	}
}
