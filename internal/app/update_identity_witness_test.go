package app

import (
	"coordica/internal/domain"
	"coordica/internal/localfile"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateWitnessRejectsChangedIdentityAndExternalConfig(t *testing.T) {
	for _, kind := range []string{"external_cert_changed", "external_missing", "owner_changed", "new_local_identity", "external_configuration_omitted"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			f := newITFixture(t)
			f.implement(t, "src/feature.txt")
			f.reviewAndValidate(t)
			p, e := f.s.Project(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.s.ProjectAction(ctx, f.owner, "pause-witness-identity", "pause", domain.VersionRequest{ExpectedVersion: p.Version}); e != nil {
				t.Fatal(e)
			}
			external := filepath.Join(t.TempDir(), "外置 CA.pem")
			ownerFile := filepath.Join(f.s.Dir, "owner.token")
			if e = localfile.WritePrivate(external, []byte("synthetic original certificate")); e != nil {
				t.Fatal(e)
			}
			if e = localfile.WritePrivate(ownerFile, []byte("synthetic original owner")); e != nil {
				t.Fatal(e)
			}
			old, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
			if e = f.s.WriteUpdateWitness(ctx, old, next, external); e != nil {
				t.Fatal(e)
			}
			if e = f.s.VerifyUpdateWitness(ctx, next, false, external); e != nil {
				t.Fatal(e)
			}
			extra := []string{external}
			switch kind {
			case "external_cert_changed":
				e = localfile.WritePrivate(external, []byte("synthetic changed certificate"))
			case "external_missing":
				e = os.Remove(external)
			case "owner_changed":
				e = localfile.WritePrivate(ownerFile, []byte("synthetic changed owner"))
			case "new_local_identity":
				e = localfile.WritePrivate(filepath.Join(f.s.Dir, "center-local-node.token"), []byte("synthetic replacement"))
			case "external_configuration_omitted":
				extra = nil
			}
			if e != nil {
				t.Fatal(e)
			}
			if e = f.s.VerifyUpdateWitness(ctx, next, true, extra...); e == nil {
				t.Fatal("changed identity admitted")
			}
			if _, e = os.Stat(filepath.Join(f.s.Dir, preservationWitnessFile)); e != nil {
				t.Fatal("failed verification consumed witness", e)
			}
		})
	}
}
