package selfupdate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupStoppedDataIncludesOriginalBytesAndPrivateManifest(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "data")
	if err := os.MkdirAll(filepath.Join(data, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, content string }{{"owner.token", "synthetic secret"}, {"nested/ledger", "fixture\x00data"}, {"empty", ""}} {
		if err := os.WriteFile(filepath.Join(data, filepath.FromSlash(tc.path)), []byte(tc.content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := backupStoppedData(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(result) != base {
		t.Fatal("backup is not a sibling")
	}
	raw, err := os.ReadFile(filepath.Join(result, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m dataBackupManifest
	if err = json.Unmarshal(raw, &m); err != nil || m.Version != 1 || len(m.Entries) != 5 {
		t.Fatalf("wrong manifest %+v %v", m, err)
	}
	for _, e := range m.Entries {
		if e.Mode.IsDir() {
			continue
		}
		path := filepath.Join(result, "data", filepath.FromSlash(e.Path))
		got, err := os.ReadFile(path)
		if err != nil || digestOf(string(got)) != e.SHA256 || int64(len(got)) != e.Size {
			t.Fatalf("bad receipt %+v %v", e, err)
		}
		want, err := os.ReadFile(filepath.Join(data, filepath.FromSlash(e.Path)))
		if err != nil || string(got) != string(want) {
			t.Fatalf("original changed %+v", e)
		}
	}
}
func TestBackupStoppedDataRejectsLinksAndCancellation(t *testing.T) {
	for _, tc := range []string{"link", "cancel"} {
		t.Run(tc, func(t *testing.T) {
			parent := t.TempDir()
			data := filepath.Join(parent, "data")
			if err := os.Mkdir(data, 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc == "link" {
				if err := os.Symlink(parent, filepath.Join(data, "link")); err != nil {
					t.Skipf("cannot create symlink: %v", err)
				}
			} else {
				cancel()
			}
			if p, err := backupStoppedData(ctx, data); err == nil || p != "" {
				t.Fatalf("unsafe backup accepted %s %v", p, err)
			}
			children, err := os.ReadDir(parent)
			if err != nil || len(children) != 1 || children[0].Name() != "data" {
				t.Fatalf("partial backup retained: %v %v", children, err)
			}
		})
	}
}
