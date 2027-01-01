package selfupdate

import (
	"path/filepath"
	"testing"
)

func TestMaintenanceParentArgumentsBindExactOldConfiguration(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "coordica.exe")
	data := filepath.Join(dir, "center")
	original := []string{"--listen", "127.0.0.1:12345", "--local-development=false"}
	args := append([]string{"--target", target, "--data", data, "--role", "serve", "--"}, original...)
	if !verifyParentArgs(args, target, data, original) {
		t.Fatal("exact original supervised flags rejected")
	}
	for _, v := range []struct {
		target, data string
		flags        []string
	}{{target, filepath.Join(dir, "different"), original}, {filepath.Join(dir, "different.exe"), data, original}, {target, data, []string{"--listen", "127.0.0.1:4000"}}, {target, data, nil}} {
		if verifyParentArgs(args, v.target, v.data, v.flags) {
			t.Fatal("unbound original launch accepted")
		}
	}
}
func TestMaintenanceStopProofRejectsPIDReuseAndOtherMatchingImage(t *testing.T) {
	tests := [][]maintenanceProcess{{{pid: 10, name: "different.exe"}}, {{pid: 12, parent: 10, name: "child.exe"}}, {{pid: 12, name: "Coordica.exe"}}}
	for _, p := range tests {
		if verifyMaintenanceProcesses(p, "coordica.exe", 99, []int{10}) == nil {
			t.Fatal("ambiguous process accepted")
		}
	}
	if e := verifyMaintenanceProcesses([]maintenanceProcess{{pid: 99, name: "coordica.exe"}, {pid: 80, name: "different.exe"}}, "coordica.exe", 99, []int{10}); e != nil {
		t.Fatal(e)
	}
}
