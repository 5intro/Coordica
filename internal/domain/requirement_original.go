package domain

import (
	"bytes"
	"encoding/base64"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The original has its own byte limit, independent of the editable body.
const MaxRequirementOriginalBytes = 64 << 10

type RequirementImport struct {
	ProjectID     string `json:"project_id"`
	Title         string `json:"title"`
	Body          string `json:"body"`
	Filename      string `json:"filename"`
	ContentBase64 string `json:"content_base64"`
}

// RequirementOriginal is provenance for the first revision. The digest covers
// the file as selected, including a possible BOM and its original line endings.
type RequirementOriginal struct {
	Filename        string `json:"filename"`
	SizeBytes       int64  `json:"size_bytes"`
	SHA256          string `json:"sha256"`
	ContentRevision int64  `json:"content_revision"`
}

type RequirementOriginalDownload struct {
	RequirementID string              `json:"requirement_id"`
	Original      RequirementOriginal `json:"original"`
	ContentBase64 string              `json:"content_base64"`
}

func validOriginalFilename(name string) bool {
	if !utf8.ValidString(name) || len(name) > 255 || strings.TrimSpace(name) != name || strings.ContainsAny(name, `/\:`) {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	ext := path.Ext(name)
	return len(name) > len(ext) && (strings.EqualFold(ext, ".txt") || strings.EqualFold(ext, ".md"))
}

// DecodeOriginal validates the bytes themselves. The browser preview, filename
// and any edits to the proposed requirement are not evidence of valid text.
func (in RequirementImport) DecodeOriginal() ([]byte, error) {
	if !validOriginalFilename(in.Filename) {
		return nil, Fail("invalid_input", "请选择文件名有效的 .txt 或 .md 规划书")
	}
	if len(in.ContentBase64) > base64.StdEncoding.EncodedLen(MaxRequirementOriginalBytes) {
		return nil, Fail("invalid_input", "规划书原件不能超过 64 KiB")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(in.ContentBase64)
	if err != nil || len(raw) > MaxRequirementOriginalBytes || strings.ContainsAny(in.ContentBase64, "\r\n") {
		return nil, Fail("invalid_input", "规划书原件编码无效或超过 64 KiB")
	}
	text := bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(text) || bytes.IndexByte(text, 0) >= 0 || len(bytes.TrimSpace(text)) == 0 {
		return nil, Fail("invalid_input", "规划书须为非空 UTF-8 文本，不能包含空字符")
	}
	return raw, nil
}
