package selfupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSupervisorCLIUsesSharedTrustAndRejectsUnsafeTargets(t *testing.T) {
	var out, errOut bytes.Buffer
	ctx := context.Background()
	if err := SupervisorCLI(ctx, []string{"--diagnose"}, "v1", &out, &errOut); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Build Build
		Trust TrustReport
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Trust.Source == "" {
		t.Fatal("invalid diagnostic", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "not-created")
	for _, args := range [][]string{
		{"--role", "host", "--target", self, "--data", data},
		{"--role", "serve", "--target", self, "--data", data},
		{"--role", "runner", "--target", self, "--data", data, "--", "--data", filepath.Join(data, "other")},
		{"--role", "runner", "--target", self},
	} {
		if err := SupervisorCLI(ctx, args, "v1", &out, &errOut); err == nil {
			t.Fatal("unsafe or incomplete supervisor target accepted")
		}
		if _, e := os.Stat(data); !os.IsNotExist(e) {
			t.Fatal("rejected supervisor touched data directory", e)
		}
	}
}
