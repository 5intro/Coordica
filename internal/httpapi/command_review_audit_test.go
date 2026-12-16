package httpapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

const commandAuditPath = "/api/v1/audit/command-reviews/"

func TestCommandReviewAuditOwnerReceipt(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	admin := f.server.AdminHandler()
	ctx := t.Context()
	owner := app.Actor{ID: "owner", Role: "owner"}
	id := app.ID("review_")
	path := commandAuditPath + id
	if err := f.server.Service.DB.Update(ctx, func(tx *store.Tx) error {
		for _, kind := range []string{"runtime.command.requested", "runtime.command.decision_recorded"} {
			if err := tx.Audit(domain.Event{Kind: kind, Time: time.Now().UTC(), ObjectID: id, Actor: "trial"}); err != nil {
				return err
			}
		}
		for range 150 {
			if err := tx.Audit(domain.Event{Kind: "runtime.command.requested", Time: time.Now().UTC(), ObjectID: app.ID("review_"), Actor: "other"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := f.server.Service
	all, err := svc.Export(ctx, owner)
	if err != nil || len(all.Events) < 152 {
		t.Fatal(err)
	}
	want := []domain.Event{all.Events[151], all.Events[150]}
	recent, err := svc.Snapshot(ctx, owner)
	if err != nil || len(recent.Events) != 150 || recent.Events[149].Sequence <= want[1].Sequence {
		t.Fatal("receipt is still in the recent window", err)
	}
	for _, h := range []http.Handler{admin, f.server.Handler()} {
		got := boundaryRequest(h, "GET", path, f.owner, "")
		var events []domain.Event
		if got.Code != 200 || got.Header().Get("Cache-Control") != "no-store" ||
			json.Unmarshal(got.Body.Bytes(), &events) != nil || !reflect.DeepEqual(events, want) {
			t.Fatalf("wrong receipt: HTTP %d %s", got.Code, got.Body.String())
		}
	}
	for _, c := range []struct {
		handler             http.Handler
		method, path, token string
		status              int
	}{
		{admin, "GET", path, "", 401},
		{admin, "GET", path, b.chat.Token, 403},
		{admin, "GET", path, f.node.Token, 403},
		{f.server.RunnerHandler(), "GET", path, f.owner, 404},
		{admin, "POST", path, f.owner, 404},
		{admin, "GET", path + "?decision=accept", f.owner, 400},
		{admin, "GET", path + "0", f.owner, 404},
		{admin, "GET", commandAuditPath + app.ID("review_"), f.owner, 404},
	} {
		got := boundaryRequest(c.handler, c.method, c.path, c.token, "")
		if got.Code != c.status || strings.Contains(got.Body.String(), id) {
			t.Fatalf("%s %s: %d %s", c.method, c.path, got.Code, got.Body.String())
		}
	}
	after, err := svc.Export(ctx, owner)
	if err != nil || !reflect.DeepEqual(after, all) {
		t.Fatal("reading the receipt mutated the Center", err)
	}
}

func TestCommandReviewAuditRequiresAttributableHistory(t *testing.T) {
	f := newBoundaryFixture(t)
	admin := f.server.AdminHandler()
	base := domain.Event{Time: time.Now().UTC(), Actor: "trial", Kind: "runtime.command.requested"}
	answer, expired := base, base
	answer.Kind = "runtime.command.decision_recorded"
	expired.Kind = "runtime.command.expired"
	foreign, private := answer, answer
	foreign.Actor = "other"
	private.Detail = "not part of the public receipt"
	for _, c := range []struct {
		name   string
		events []domain.Event
		status int
	}{
		{"request only", []domain.Event{base}, 200},
		{"expired", []domain.Event{base, expired}, 200},
		{"no original", []domain.Event{answer}, 404},
		{"wrong principal", []domain.Event{base, foreign}, 404},
		{"unexpected detail", []domain.Event{base, private}, 404},
		{"ambiguous", []domain.Event{base, answer, expired}, 404},
		{"duplicate", []domain.Event{base, base}, 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			id := app.ID("review_")
			if err := f.server.Service.DB.Update(t.Context(), func(tx *store.Tx) error {
				for _, e := range c.events {
					e.ObjectID = id
					if err := tx.Audit(e); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			got := boundaryRequest(admin, "GET", commandAuditPath+id, f.owner, "")
			if got.Code != c.status || strings.Contains(got.Body.String(), private.Detail) {
				t.Fatalf("unexpected response: %d %s", got.Code, got.Body.String())
			}
		})
	}
}
