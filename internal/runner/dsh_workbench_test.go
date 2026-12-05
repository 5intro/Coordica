package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDSHWorkbenchAdmissionHoldsMarkerAndRespectsPendingClaim(t *testing.T) {
	data := t.TempDir()
	r := &Runner{config: Config{DataDir: data}, lastLog: make(map[string]string)}
	ctx := t.Context()
	if r.dshWorkbenchBlocksClaim(ctx, true) {
		t.Fatal("default Runner admission was blocked without a marker")
	}
	marker := filepath.Join(data, DSHWorkbenchResumeMarker)
	if err := os.WriteFile(marker, []byte("unresolved pilot"), 0600); err != nil {
		t.Fatal(err)
	}
	if !r.dshWorkbenchBlocksClaim(ctx, true) {
		t.Fatal("disabling the pilot bypassed an unresolved process hold")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	claim := filepath.Join(data, "claim.json")
	if err := os.WriteFile(claim, []byte("ordinary claim reply unknown"), 0600); err != nil {
		t.Fatal(err)
	}
	var idle bool
	r.DSHWorkbenchResume = func(_ context.Context, canStart bool) (bool, error) {
		idle = canStart
		return false, nil
	}
	if r.dshWorkbenchBlocksClaim(ctx, true) || idle {
		t.Fatal("pilot could overtake an unresolved ordinary claim")
	}
	if err := os.Remove(claim); err != nil {
		t.Fatal(err)
	}
	if r.dshWorkbenchBlocksClaim(ctx, false) || idle {
		t.Fatal("pilot could run while an ordinary slot is occupied")
	}
	if r.dshWorkbenchBlocksClaim(ctx, true) || !idle {
		t.Fatal("idle Runner did not offer the pilot its slot")
	}
}
