// Package repopath provides pure repository-relative path and sensitive-path checks.
package repopath

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

// ErrInvalidPath identifies paths that are not unambiguous repository-relative
// paths. Validation preserves accepted paths rather than cleaning them.
var ErrInvalidPath = errors.New("invalid repository path")

// ValidatePath checks a UTF-8, slash-separated repository-relative path.
// Tabs, newlines, spaces, and Unicode are allowed in path components.
func ValidatePath(name string) error {
	if name == "" {
		return fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w: invalid UTF-8", ErrInvalidPath)
	}
	if strings.ContainsAny(name, "\\\x00") {
		return fmt.Errorf("%w: backslash or NUL", ErrInvalidPath)
	}
	if strings.HasPrefix(name, "/") || hasDrivePrefix(name) {
		return fmt.Errorf("%w: absolute or drive-relative path", ErrInvalidPath)
	}
	for _, component := range strings.Split(name, "/") {
		if component == "" || component == "." || component == ".." {
			return fmt.Errorf("%w: empty, dot, or dot-dot component", ErrInvalidPath)
		}
	}
	return nil
}

func hasDrivePrefix(name string) bool {
	return len(name) >= 2 && name[1] == ':' &&
		((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z'))
}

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
