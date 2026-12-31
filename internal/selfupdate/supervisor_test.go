package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A real child executable fixture participates in the two-phase readiness
// handoff. It intentionally has no production harness/API calls. Unlike a
// mocked PID, exec.Cmd.Wait supplies actual stopped-process evidence.
const supervisorFixture = `package main
import("encoding/json";"os";"path/filepath";"runtime";"runtime/debug";"time")
type build struct{Commit string; Time time.Time; Platform string; Clean bool}
type receipt struct{Nonce string; PID int; Build build}
func write(path string,v any){b,e:=json.Marshal(v);if e!=nil{panic(e)};if e=os.WriteFile(path+".tmp",b,0600);e!=nil{panic(e)};if e=os.Rename(path+".tmp",path);e!=nil{panic(e)}}
func main(){
 data:=os.Args[3]; dir:=os.Getenv("COORDICA_SUPERVISED_CONTROL"); nonce:=os.Getenv("COORDICA_SUPERVISED_NONCE")
 b:=build{Platform:runtime.GOOS+"-"+runtime.GOARCH,Clean:true}; inf,_:=debug.ReadBuildInfo();for _,s:=range inf.Settings{if s.Key=="vcs.revision"{b.Commit=s.Value};if s.Key=="vcs.time"{b.Time,_=time.Parse(time.RFC3339,s.Value)}}
 r:=receipt{nonce,os.Getpid(),b}; for _,p:=range [][2]string{{"ready.json","permit.json"},{"started.json","active.json"}}{write(filepath.Join(dir,p[0]),r);deadline:=time.Now().Add(10*time.Second);for {if _,e:=os.Stat(filepath.Join(dir,p[1]));e==nil{break};if time.Now().After(deadline){os.Exit(2)};time.Sleep(10*time.Millisecond)}}
 if VERSION=="new"{if e:=os.WriteFile(filepath.Join(data,"new-ran"),[]byte(b.Commit),0600);e!=nil{panic(e)};return}
 raw,e:=os.ReadFile(os.Getenv("FIXTURE_OFFER"));if e!=nil{panic(e)};var req map[string]any;if e=json.Unmarshal(raw,&req);e!=nil{panic(e)};req["nonce"]=nonce;write(filepath.Join(dir,"install.json"),req)
}
`

func TestSupervisorTransitionsActualChildToSignedNewBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds actual child fixtures")
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	if ArtifactName(platform) == "" {
		t.Skip("unsupported release platform")
	}
	root := t.TempDir()
	repo, data := filepath.Join(root, "repo"), filepath.Join(root, "data")
	cmdDir := filepath.Join(repo, "cmd", "coordica")
	for _, dir := range []string{cmdDir, filepath.Join(data, "updates")} {
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module coordica\n\ngo 1.26.0\n"), 0600); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Truncate(time.Second)
	run := func(at time.Time, name string, args ...string) string {
		t.Helper()
		c := exec.Command(name, args...)
		c.Dir = repo
		c.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+at.Format(time.RFC3339), "GIT_COMMITTER_DATE="+at.Format(time.RFC3339))
		out, e := c.CombinedOutput()
		if e != nil {
			t.Fatalf("%s %v: %v %s", name, args, e, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(now, "git", "init", "-q")
	build := func(version, path string, at time.Time) string {
		// The fixture receives only the supervisor's fixed launch arguments.
		source := strings.ReplaceAll(supervisorFixture, "VERSION", `"`+version+`"`)
		if e := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte(source), 0600); e != nil {
			t.Fatal(e)
		}
		run(at, "git", "add", "go.mod", "cmd/coordica/main.go")
		run(at, "git", "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", version)
		revision := run(at, "git", "rev-parse", "HEAD")
		run(at, "go", "build", "-buildvcs=true", "-o", path, "./cmd/coordica")
		return revision
	}
	target := filepath.Join(root, "coordica"+filepath.Ext(ArtifactName(platform)))
	candidate := filepath.Join(data, "updates", "fixture"+filepath.Ext(ArtifactName(platform))+".verified")
	oldCommit := build("old", target, now.Add(-2*time.Minute))
	nextAt := now.Add(-time.Minute)
	newCommit := build("new", candidate, nextAt)
	artifactBytes, e := os.ReadFile(candidate)
	if e != nil {
		t.Fatal(e)
	}
	hash := sha256.Sum256(artifactBytes)
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	m := Manifest{Format: 1, Repository: Repository, Tag: "v0.2.6", Commit: newCommit, CommitTime: nextAt, Expires: now.Add(time.Hour), APIVersion: "v1", Artifacts: []Artifact{{Platform: platform, Name: ArtifactName(platform), Size: int64(len(artifactBytes)), SHA256: hex.EncodeToString(hash[:])}}}
	payload, _ := json.Marshal(m)
	signed, _ := json.Marshal(envelope{Payload: base64.StdEncoding.EncodeToString(payload), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload))})
	id := sha256.Sum256(signed)
	raw, _ := json.Marshal(installRequest{OfferID: hex.EncodeToString(id[:]), Signed: signed, StagedName: filepath.Base(candidate)})
	plan := filepath.Join(root, "fixture-plan.json")
	if e = os.WriteFile(plan, raw, 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("FIXTURE_OFFER", plan)
	if e = os.WriteFile(filepath.Join(data, "original-ledger"), []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	if e = Supervise(ctx, SupervisorConfig{Target: target, Data: data, APIVersion: "v1", Args: []string{"serve", "--data", data}, Key: pub, Stdout: os.Stdout, Stderr: os.Stderr}); e != nil {
		t.Fatal(e)
	}
	installed, e := readInstalledBuild(target)
	if e != nil || installed.Commit != newCommit || installed.Commit == oldCommit {
		t.Fatalf("wrong installed receipt %+v %v", installed, e)
	}
	actual, e := os.ReadFile(filepath.Join(data, "new-ran"))
	if e != nil || string(actual) != newCommit {
		t.Fatalf("new process not observed %q %v", actual, e)
	}
	original, e := os.ReadFile(filepath.Join(data, "original-ledger"))
	if e != nil || string(original) != "original" {
		t.Fatalf("original state changed %q %v", original, e)
	}
}

func TestSupervisorRejectsVolumeRootBeforeEnrollment(t *testing.T) {
	dir := t.TempDir()
	data := filepath.VolumeName(dir) + string(filepath.Separator)
	if runtime.GOOS == "windows" {
		// The normal executable-inside-data check does not cover other drives.
		data = `D:\`
		if strings.EqualFold(filepath.VolumeName(dir), "D:") {
			data = `C:\`
		}
	}
	for _, role := range []string{"serve", "runner"} {
		c := SupervisorConfig{
			Target: filepath.Join(dir, "absent"), Data: data, APIVersion: "v1",
			Args: []string{role, "--data", data}, Key: make(ed25519.PublicKey, ed25519.PublicKeySize),
		}
		if err := Supervise(t.Context(), c); err == nil || !strings.Contains(err.Error(), "volume root") {
			t.Fatalf("%s did not reject a volume root before inspecting the executable: %v", role, err)
		}
	}
}
