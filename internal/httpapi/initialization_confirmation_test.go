package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func TestInitializationConfirmationOutsideRecentAudit(t *testing.T) {
	b := newPreparationBridge(t)
	f := b.fixture
	seedHTTPBaseline(t, f.server.Service)
	handler := f.server.AdminHandler()
	svc := f.server.Service
	ctx := t.Context()
	owner := app.Actor{ID: "owner", Role: "owner"}
	before, err := svc.Snapshot(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	var original domain.Event
	for _, event := range before.Events {
		if event.Kind == "initialization.confirmed" && event.ObjectID == before.Project.ID && event.Detail == before.Initialization.ApprovedDigest {
			original = event
			break
		}
	}
	if original.Sequence == 0 {
		t.Fatal("Owner confirmation missing from audit")
	}
	if err = svc.DB.Update(ctx, func(tx *store.Tx) error {
		differentProject, differentDigest, differentKind := original, original, original
		differentProject.ObjectID, differentProject.Actor = "other-project", "wrong-project"
		differentDigest.Detail, differentDigest.Actor = strings.Repeat("f", 64), "wrong-digest"
		differentKind.Kind, differentKind.Actor = "other.event", "wrong-kind"
		for range 150 {
			if err := tx.Audit(domain.Event{Time: time.Now(), Actor: "fixture", Kind: "fixture.audit"}); err != nil {
				return err
			}
		}
		for _, event := range []domain.Event{differentProject, differentDigest, differentKind} {
			if err := tx.Audit(event); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	recent, err := svc.Snapshot(ctx, owner)
	if err != nil || len(recent.Events) != 150 || recent.Events[149].Sequence <= original.Sequence {
		t.Fatal("fixture did not move the original out of the default window", err)
	}
	path := func(project, version, digest string) string {
		return "/api/v1/initialization/confirmation?" + url.Values{
			"project": {project}, "version": {version}, "digest": {digest},
		}.Encode()
	}
	version := strconv.FormatInt(before.Initialization.ApprovedVersion, 10)
	exact := path(original.ObjectID, version, original.Detail)
	w := boundaryRequest(handler, "GET", exact, f.owner, "")
	var got domain.Event
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, original) {
		t.Fatalf("wrong confirmation: HTTP %d %s", w.Code, w.Body.String())
	}
	for _, check := range []struct {
		handler http.Handler
		token   string
		path    string
		want    int
	}{
		{handler, "", exact, http.StatusUnauthorized},
		{handler, f.node.Token, exact, http.StatusForbidden},
		{handler, b.chat.Token, exact, http.StatusForbidden},
		{f.server.RunnerHandler(), f.owner, exact, http.StatusNotFound},
		{handler, f.owner, path("other-project", version, original.Detail), http.StatusNotFound},
		{handler, f.owner, path(original.ObjectID, version, strings.Repeat("f", 64)), http.StatusNotFound},
		{handler, f.owner, path(original.ObjectID, "0", original.Detail), http.StatusNotFound},
		{handler, f.owner, path(original.ObjectID, version+"x", original.Detail), http.StatusNotFound},
	} {
		refused := boundaryRequest(check.handler, "GET", check.path, check.token, "")
		if refused.Code != check.want || strings.Contains(refused.Body.String(), original.Detail) {
			t.Fatalf("confirmation exposed or wrong response: HTTP %d %s", refused.Code, refused.Body.String())
		}
	}
	after, err := svc.Snapshot(ctx, owner)
	if err != nil || !reflect.DeepEqual(recent, after) {
		t.Fatal("lookup changed state or the default window", err)
	}
}
