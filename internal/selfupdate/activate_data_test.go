package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestActivateStoppedDataTreatsBinaryAndDataAsOneRecovery(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		stopped                     bool
		state, wantBinary, wantData string
	}{
		{"confirmed stop", true, "rolled_back", "old", "old ledger"},
		{"unconfirmed stop", false, "rollback_blocked", "new", "new ledger"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target, candidate, data := filepath.Join(dir, "coordica"), filepath.Join(dir, "candidate"), filepath.Join(dir, "data")
			if err := os.Mkdir(data, 0700); err != nil {
				t.Fatal(err)
			}
			ledger := filepath.Join(data, "ledger")
			for path, content := range map[string]string{target: "old", candidate: "new", ledger: "old ledger"} {
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p := preparedActivation{target: target, candidate: candidate, incumbentSHA: digestOf("old"), offer: Offer{Artifact: Artifact{Size: 3, SHA256: digestOf("new")}}}
			result, err := activateStoppedData(t.Context(), p, data, func() (bool, error) {
				if err := os.WriteFile(ledger, []byte("new ledger"), 0600); err != nil {
					t.Fatal(err)
				}
				return tc.stopped, errors.New("startup failed")
			})
			if err == nil || result.State != tc.state {
				t.Fatalf("result %+v %v", result, err)
			}
			for path, want := range map[string]string{target: tc.wantBinary, ledger: tc.wantData, filepath.Join(result.DataBackup, "data", "ledger"): "old ledger"} {
				got, e := os.ReadFile(path)
				if e != nil || string(got) != want {
					t.Fatalf("%s: %q %v", path, got, e)
				}
			}
			if tc.stopped {
				got, e := os.ReadFile(filepath.Join(result.FailedData, "ledger"))
				if e != nil || string(got) != "new ledger" {
					t.Fatalf("failed data not preserved %q %v", got, e)
				}
			}
		})
	}
}
