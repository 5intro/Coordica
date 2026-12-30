package selfupdate

import (
	"crypto/ed25519"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"
)

// preparedActivation is internal to the trusted local lifecycle. Its paths
// are captured at launch and derived from the staged offer, never from HTTP.
type preparedActivation struct {
	target, candidate, incumbentSHA string
	offer                           Offer
}

// prepareActivation is non-mutating. An expired offer or mismatched executable
// must fail here even if an earlier download was successfully staged. The
// caller must still fence admission, stop all users of the executable and
// data, back up the data and hold the maintenance lease before replacement.
func prepareActivation(raw []byte, key ed25519.PublicKey, now time.Time, current Build, apiVersion, offerID, target, candidate string) (preparedActivation, error) {
	var p preparedActivation
	d := sha256.Sum256(raw)
	if hex.EncodeToString(d[:]) != offerID {
		return p, errors.New("activation offer identity changed")
	}
	m, err := Verify(raw, key, now)
	if err != nil {
		return p, err
	}
	a, available, err := Select(m, current, apiVersion)
	if err != nil || !available {
		return p, errors.New("signed update no longer applies")
	}
	if !filepath.IsAbs(target) || !filepath.IsAbs(candidate) || target == candidate {
		return p, errors.New("invalid activation paths")
	}
	old, err := openRegular(target)
	if err != nil {
		return p, err
	}
	defer old.Close()
	oldInfo, err := buildinfo.Read(old)
	if err != nil || !matchesBuild(oldInfo, current.Commit, current.Time, current.Platform) {
		return p, errors.New("installed executable no longer matches running build")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(old, maxArtifact+1))
	if err != nil || n <= 0 || n > maxArtifact {
		return p, errors.New("cannot identify installed executable")
	}
	next, err := openRegular(candidate)
	if err != nil {
		return p, err
	}
	defer next.Close()
	if err = verifyArtifact(next, io.Discard, a); err != nil {
		return p, err
	}
	nextInfo, err := buildinfo.Read(next)
	if err != nil || !matchesBuild(nextInfo, m.Commit, m.CommitTime, a.Platform) {
		return p, errors.New("staged executable build provenance does not match signed release")
	}
	return preparedActivation{target: target, candidate: candidate, incumbentSHA: hex.EncodeToString(h.Sum(nil)), offer: Offer{ID: offerID, Tag: m.Tag, Commit: m.Commit, Artifact: a}}, nil
}

func openRegular(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errors.New("executable is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		_ = file.Close()
		return nil, errors.New("executable identity changed while opening")
	}
	return file, nil
}

func matchesBuild(info *debug.BuildInfo, revision string, commitTime time.Time, platform string) bool {
	if info == nil || info.Path != "coordica/cmd/coordica" || info.Main.Path != "coordica" {
		return false
	}
	settings := make(map[string]string, len(info.Settings))
	for _, s := range info.Settings {
		if _, present := settings[s.Key]; present {
			return false
		}
		settings[s.Key] = s.Value
	}
	compiledAt, err := time.Parse(time.RFC3339, settings["vcs.time"])
	return err == nil && compiledAt.Equal(commitTime) &&
		settings["vcs"] == "git" && settings["vcs.modified"] == "false" &&
		settings["vcs.revision"] == revision && settings["GOOS"]+"-"+settings["GOARCH"] == platform
}
