//go:build windows

package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"coordica/internal/localfile"
)

func TestLegacySupervisorSeesClosedCompleteReadinessAnnouncement(t *testing.T) {
	for i := 0; i < 30; i++ {
		dir := t.TempDir()
		mustFixture(t, localfile.Protect(dir))
		r := childReceipt{Nonce: strings.Repeat("a", 64), PID: os.Getpid(), Build: CurrentBuild()}
		for _, name := range []string{"ready.json", "started.json"} {
			done := make(chan error, 1)
			go func() {
				limit := time.Now().Add(3 * time.Second)
				for time.Now().Before(limit) {
					var got childReceipt
					err := readControl(dir, name, &got)
					if err == nil {
						if got.Nonce != r.Nonce || got.PID != r.PID || !equalBuild(got.Build, r.Build) {
							done <- errors.New("partial or incorrect readiness receipt")
							return
						}
						done <- nil
						return
					}
					// Exact old supervisor rule: only a missing name is retryable.
					if !errors.Is(err, os.ErrNotExist) {
						done <- err
						return
					}
					time.Sleep(time.Millisecond)
				}
				done <- errors.New("legacy readiness reader timed out")
			}()
			mustFixture(t, writeReadinessAnnouncement(dir, name, r))
			mustFixture(t, <-done)
			mustFixture(t, localfile.CheckPrivate(filepath.Join(dir, name)))
			mustFixture(t, writeReadinessAnnouncement(dir, name, r))
			wrong := r
			wrong.Nonce = strings.Repeat("b", 64)
			if err := writeReadinessAnnouncement(dir, name, wrong); err == nil {
				t.Fatal("overwrote immutable readiness receipt")
			}
			var got childReceipt
			mustFixture(t, readControl(dir, name, &got))
			if got.Nonce != r.Nonce {
				t.Fatal("changed receipt identity")
			}
		}
	}
}
