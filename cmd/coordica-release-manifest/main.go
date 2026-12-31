package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"coordica/internal/domain"
	"coordica/internal/localfile"
	"coordica/internal/selfupdate"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: coordica-release-manifest keygen|sign")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "keygen":
		out := f.String("out", "", "New private seed file (outside repository, never overwritten)")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *out == "" || f.NArg() != 0 {
			return errors.New("keygen requires --out")
		}
		seed := make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(seed); err != nil {
			return err
		}
		if err := writeNew(*out, []byte(base64.StdEncoding.EncodeToString(seed)+"\n")); err != nil {
			return err
		}
		pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
		fmt.Println("Public key only:", base64.StdEncoding.EncodeToString(pub))
		return nil
	case "sign":
		dir := f.String("artifacts", "", "Immutable directory containing all three raw platform builds, or explicit Windows-only build")
		platform := f.String("platform", "", "Explicit Windows-only release (windows-amd64); omit for all three")
		seedPath := f.String("seed-file", "", "Private signing seed file")
		tag := f.String("tag", "", "Exact GitHub release tag")
		revision := f.String("commit", "", "Expected full clean source commit SHA")
		days := f.Int("expires-days", 30, "Manifest validity in days (1–365)")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *dir == "" || *seedPath == "" || *tag == "" || *revision == "" || *days < 1 || *days > 365 || f.NArg() != 0 {
			return errors.New("sign requires artifacts, seed-file, tag, commit and valid expiry")
		}
		platformSupplied := false
		f.Visit(func(v *flag.Flag) {
			if v.Name == "platform" {
				platformSupplied = true
			}
		})
		if platformSupplied && *platform != "windows-amd64" {
			return errors.New("--platform must be windows-amd64; omit for all three")
		}
		raw, err := os.ReadFile(*seedPath)
		if err != nil {
			return err
		}
		seed, err := selfupdate.ReadSeed(raw)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		expires := now.Add(time.Duration(*days) * 24 * time.Hour)
		var signed []byte
		if platformSupplied {
			signed, err = selfupdate.SignedPlatformRelease(*dir, *tag, *revision, domain.APIVersion, *platform, expires, now, seed)
		} else {
			signed, err = selfupdate.SignedRelease(*dir, *tag, *revision, domain.APIVersion, expires, now, seed)
		}
		if err != nil {
			return err
		}
		path := filepath.Join(*dir, "coordica-update-v1.json")
		if err = writeNew(path, signed); err != nil {
			return err
		}
		fmt.Println("Signed manifest saved locally; no release published:", path)
		return nil
	default:
		return errors.New("usage: coordica-release-manifest keygen|sign")
	}
}
func writeNew(path string, raw []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(path)
		}
	}()
	if err = localfile.Protect(path); err != nil {
		return err
	}
	if _, err = f.Write(raw); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}
