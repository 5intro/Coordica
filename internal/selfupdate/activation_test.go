package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func digestOf(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }
func TestStoppedActivationVerifiesReplacementAndRollback(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		stopped               bool
		fail                  bool
		wantState, wantBinary string
	}{{"ready", false, false, "ready", "new"}, {"failed-stopped", true, true, "rolled_back", "old"}, {"failed-unknown", false, true, "rollback_blocked", "new"}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "coordica")
			candidate := filepath.Join(dir, "staged")
			if err := os.WriteFile(target, []byte("old"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(candidate, []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			a := Artifact{Size: 3, SHA256: digestOf("new")}
			result, err := replaceStopped(target, candidate, digestOf("old"), a, func() (bool, error) {
				if tc.fail {
					return tc.stopped, errors.New("startup probe failed")
				}
				return tc.stopped, nil
			})
			if (err != nil) != tc.fail || result.State != tc.wantState {
				t.Fatalf("activation: %+v %v", result, err)
			}
			got, _ := os.ReadFile(target)
			backup, _ := os.ReadFile(result.Backup)
			if string(got) != tc.wantBinary || string(backup) != "old" {
				t.Fatalf("binary or backup mismatch %q %q", got, backup)
			}
		})
	}
}
func TestStoppedActivationRejectsChangedIncumbentOrCorruptCandidateBeforeReplacement(t *testing.T) {
	for _, tc := range []struct{ oldSHA, newSHA string }{{digestOf("wrong"), digestOf("new")}, {digestOf("old"), digestOf("wrong")}} {
		dir := t.TempDir()
		target := filepath.Join(dir, "coordica")
		candidate := filepath.Join(dir, "staged")
		_ = os.WriteFile(target, []byte("old"), 0700)
		_ = os.WriteFile(candidate, []byte("new"), 0600)
		if _, err := replaceStopped(target, candidate, tc.oldSHA, Artifact{Size: 3, SHA256: tc.newSHA}, func() (bool, error) { t.Fatal("probe must not run for invalid artifact"); return true, nil }); err == nil {
			t.Fatal("invalid replacement accepted")
		}
		got, _ := os.ReadFile(target)
		if string(got) != "old" {
			t.Fatal("incumbent changed")
		}
	}
}
