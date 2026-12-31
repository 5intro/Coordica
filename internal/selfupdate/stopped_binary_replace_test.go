package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"coordica/internal/localfile"
)

func TestStoppedBinaryRetryRequiresUnchangedExactSiblings(t *testing.T) {
	transient := errors.New("fixture temporary move denial")
	for _, changed := range []string{"none", "source", "target", "unknown-target"} {
		t.Run(changed, func(t *testing.T) {
			dir := t.TempDir()
			source, target := filepath.Join(dir, "incoming"), filepath.Join(dir, "program")
			for path, body := range map[string]string{source: "new", target: "old"} {
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			targetSHA := digestOf("old")
			if changed == "unknown-target" {
				targetSHA = ""
			}
			err := retryStoppedBinaryMove(source, target, digestOf("new"), targetSHA, 3, 3, func(from, to string) error {
				calls++
				if calls == 1 {
					path := ""
					if changed == "source" {
						path = from
					} else if changed == "target" {
						path = to
					}
					if path != "" {
						if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					return transient
				}
				return localfile.Replace(from, to)
			}, func(err error) bool { return errors.Is(err, transient) }, time.Second, time.Millisecond)
			if changed == "none" {
				if err != nil || calls != 2 || checkDigest(target, digestOf("new"), 3) != nil {
					t.Fatalf("unchanged retry failed: %v calls=%d", err, calls)
				}
			} else if err == nil || calls != 1 {
				t.Fatalf("changed or unknown identity retried: %v calls=%d", err, calls)
			}
		})
	}
}

func TestStoppedBinaryRetryEndsAndKeepsOriginalAfterPersistentDenial(t *testing.T) {
	dir := t.TempDir()
	source, target := filepath.Join(dir, "incoming"), filepath.Join(dir, "program")
	for path, body := range map[string]string{source: "new", target: "old"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	denied := errors.New("fixture persistent denial")
	calls := 0
	err := retryStoppedBinaryMove(source, target, digestOf("new"), digestOf("old"), 3, 3, func(string, string) error { calls++; return denied }, func(err error) bool { return errors.Is(err, denied) }, 20*time.Millisecond, time.Millisecond)
	if !errors.Is(err, denied) || calls < 1 || checkDigest(target, digestOf("old"), 3) != nil || checkDigest(source, digestOf("new"), 3) != nil {
		t.Fatalf("persistent denial did not preserve both siblings: calls=%d %v", calls, err)
	}
}
