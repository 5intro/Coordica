package runner

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"coordica/internal/domain"
)

func TestScopeOwnerStopPreservesBeforeRetiringUncertainRun(t *testing.T) {
	for _, recovery := range []string{"restart", "poll"} {
		t.Run(recovery, func(t *testing.T) {
			ctx := context.Background()
			f := newIntentFixture(t)
			r, record := f.r, f.record
			run := record.Assignment.Run
			if err := os.MkdirAll(filepath.Dir(record.WorkDir), 0700); err != nil {
				t.Fatal(err)
			}
			if err := r.git.CloneSnapshot(ctx, f.inputBundle, f.base, record.WorkDir); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(record.WorkDir, "test", "greeting.test.mjs")
			if err := os.WriteFile(path, []byte("saved work"), 0600); err != nil {
				t.Fatal(err)
			}
			in := domain.RunScopeRequest{Generation: run.Generation, Paths: []string{"src/router.mjs"}, Reason: "Need shared route"}
			if _, err := f.s.RequestScope(ctx, f.node, "scope", run.ID, in); err != nil {
				t.Fatal(err)
			}
			record.Request = &domain.CompleteRequest{Generation: run.Generation, Status: "stopped", Quiescent: false}
			if err := r.deliver(ctx, record); err != nil {
				t.Fatal(err)
			}
			dir := scopePreservationDir(r.config.DataDir, run.ID)
			lost := f.snapshot(t).Runs[0]
			if _, err := os.Stat(dir); !os.IsNotExist(err) || lost.State != "lost" || lost.Quiescent || lost.ScopePreservation != nil {
				t.Fatal("unknown stop produced preservation")
			}
			stop := domain.StopConfirmation{ExpectedVersion: lost.Version, Evidence: "Fixture process tree verified stopped"}
			if _, err := f.s.ConfirmStopped(ctx, f.owner, "stop", run.ID, stop); err != nil {
				t.Fatal(err)
			}
			// Drop the committed late ACK. A fresh read must settle it without
			// replaying Complete or creating a second preservation record.
			next, sent := r.http.Transport, 0
			r.http.Transport = intentTransport(func(req *http.Request) (*http.Response, error) {
				res, err := next.RoundTrip(req)
				if err == nil && strings.HasSuffix(req.URL.Path, "/scope-preservation") && res.StatusCode == http.StatusOK {
					sent++
					res.Body.Close()
					return nil, io.ErrUnexpectedEOF
				}
				return res, err
			})
			if recovery == "restart" {
				if err := r.recoverRecords(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				r.refreshStopConfirmations(ctx, []domain.Run{run})
				if _, err := os.Stat(r.spoolPath(run.ID)); err != nil {
					t.Fatal("lost ACK prematurely retired handoff", err)
				}
				r.refreshStopConfirmations(ctx, []domain.Run{run})
			}
			snap := f.snapshot(t)
			got := snap.Runs[0]
			saved, err := loadScopeRecord(dir)
			if err != nil || saved.Receipt.State != "preserved" || !reflect.DeepEqual(got.ScopePreservation, &saved.Receipt) ||
				!reflect.DeepEqual(snap.ScopeRequests[0].Preservation, &saved.Receipt) || got.ElapsedSeconds != lost.ElapsedSeconds {
				t.Fatal("missing or changed original preservation", err)
			}
			if _, err := os.Stat(r.spoolPath(run.ID)); !os.IsNotExist(err) || sent != 1 || f.completeCalls != 1 {
				t.Fatal("did not settle exactly once", err, sent, f.completeCalls)
			}
		})
	}
}
