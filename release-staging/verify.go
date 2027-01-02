// Staging branch only. Invoked inside the exact merged source checkout after
// the signed manifest arrives. Does not read a private key or publish anything.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/domain"
	"coordica/internal/selfupdate"
)

const publicKey = "1ODV1G58zyEU+OeskSo6QfcxiOXm9doV/s6uLCsUuTA="
const tag = "v0.2.6-p3.11"

func verify(dir, path, commit string) error {
	key, err := base64.StdEncoding.Strict().DecodeString(publicKey)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
	f.Close()
	if err != nil {
		return err
	}
	m, err := selfupdate.Verify(raw, ed25519.PublicKey(key), time.Now().UTC())
	if err != nil {
		return err
	}
	if m.Tag != tag || m.Commit != commit || m.Repository != selfupdate.Repository || m.APIVersion != domain.APIVersion || len(m.Artifacts) != 3 {
		return fmt.Errorf("wrong signed release identity or incomplete platform set")
	}
	seen := map[string]bool{}
	for _, a := range m.Artifacts {
		p := filepath.Join(dir, a.Name)
		st, e := os.Lstat(p)
		if e != nil || !st.Mode().IsRegular() || st.Size() != a.Size {
			return fmt.Errorf("wrong file size/type: %s", a.Name)
		}
		b, e := buildinfo.ReadFile(p)
		if e != nil {
			return e
		}
		s := map[string]string{}
		for _, k := range b.Settings {
			if _, ok := s[k.Key]; ok {
				return fmt.Errorf("duplicate build setting")
			}
			s[k.Key] = k.Value
		}
		when, e := time.Parse(time.RFC3339, s["vcs.time"])
		if e != nil || !m.CommitTime.Equal(when) || b.Path != "coordica/cmd/coordica" || b.Main.Path != "coordica" ||
			s["vcs"] != "git" || s["vcs.modified"] != "false" || s["vcs.revision"] != commit || s["GOOS"]+"-"+s["GOARCH"] != a.Platform || seen[a.Platform] {
			return fmt.Errorf("wrong binary provenance: %s", a.Name)
		}
		f, e := os.Open(p)
		if e != nil {
			return e
		}
		h := sha256.New()
		n, e := io.Copy(h, io.LimitReader(f, a.Size+1))
		f.Close()
		if e != nil || n != a.Size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
			return fmt.Errorf("wrong artifact digest: %s", a.Name)
		}
		seen[a.Platform] = true
	}
	for _, p := range []string{"linux-amd64", "darwin-arm64", "windows-amd64"} {
		if !seen[p] {
			return fmt.Errorf("missing platform %s", p)
		}
	}
	fmt.Println("Signed manifest, exact commit, and three raw platform artifacts verified")
	return nil
}
func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: verify DIR MANIFEST COMMIT")
		os.Exit(2)
	}
	if err := verify(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
