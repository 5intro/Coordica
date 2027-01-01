package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"coordica/internal/apiclient"
	"coordica/internal/domain"
	"coordica/internal/store"
)

func seedCtlBudgetTask(t *testing.T, f *ctlJSONFixture, secs int64) domain.Task {
	t.Helper()
	task := domain.Task{
		ID: "budget-fixture", Version: 1, State: "ready", HoldReason: "human_decision",
		Title: "Only edit repair limit", ApprovedVersion: 1, AuthorizationVersion: 1,
		BudgetSeconds: secs, UsedSeconds: 25, MaxRunSeconds: 900,
		MaxRepairs: 1, Repairs: 1, MaxRetries: 2, Retries: 1,
	}
	if err := f.service.DB.Update(t.Context(), func(tx *store.Tx) error { return tx.Put("task", task.ID, task) }); err != nil {
		t.Fatal(err)
	}
	return task
}

func TestCtlTaskBudgetPatchMatchesDirectHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, body           string
		initial, wantSeconds int64
		wantRepairs          int
		status               int
	}{
		{"repair only", `{"expected_version":1,"max_repairs":2,"reason":"one more repair"}`, 0, 0, 2, 200},
		{"positive unchanged", `{"expected_version":1,"max_repairs":2,"reason":"one more repair"}`, 3600, 3600, 2, 200},
		{"explicit old zero", `{"expected_version":1,"budget_seconds":0,"max_repairs":2,"max_retries":2,"reason":"legacy full request"}`, 0, 0, 2, 200},
		{"legacy positive", `{"expected_version":1,"budget_seconds":7200,"max_repairs":2,"max_retries":2,"reason":"legacy full request"}`, 3600, 7200, 2, 200},
		{"clear explicit", `{"expected_version":1,"clear_time_limit":true,"budget_seconds":0,"reason":"clear time limit"}`, 3600, 0, 1, 200},
		{"clear not confirmed", `{"expected_version":1,"budget_seconds":0,"reason":"clear time limit"}`, 3600, 3600, 1, 400},
		{"duplicate key", `{"expected_version":1,"budget_seconds":0,"budget_seconds":3600,"reason":"duplicate"}`, 3600, 3600, 1, 400},
		{"case alias", `{"expected_version":1,"max_repairs":2,"MAX_REPAIRS":4,"reason":"duplicate alias"}`, 0, 0, 1, 400},
		{"null field", `{"expected_version":1,"budget_seconds":null,"max_repairs":2,"reason":"ambiguous"}`, 0, 0, 1, 400},
		{"missing version", `{"max_repairs":2,"reason":"ambiguous"}`, 0, 0, 1, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "tasks/budget-fixture/budget"
			f := newCtlJSONFixture(t, 1)
			original := seedCtlBudgetTask(t, f, tc.initial)
			status, raw := f.post(t, path, tc.body)
			if status != tc.status {
				t.Fatalf("direct HTTP: status %d body %s", status, raw)
			}
			want := original
			if status == http.StatusOK {
				want.Version++
				want.BudgetSeconds, want.MaxRepairs = tc.wantSeconds, tc.wantRepairs
				var got domain.Task
				if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("direct mutation changed unrelated data: %+v %+v %v", got, want, err)
				}
			}
			for _, source := range []string{"file", "stdin"} {
				t.Run(source, func(t *testing.T) {
					f := newCtlJSONFixture(t, 1)
					seedCtlBudgetTask(t, f, tc.initial)
					result, err := f.ctl(t, http.MethodPost, path, source, tc.body)
					if tc.status == http.StatusOK {
						var got domain.Task
						if err != nil || json.Unmarshal(result, &got) != nil || !reflect.DeepEqual(got, want) {
							t.Fatalf("CLI mismatch: %+v %+v %v", got, want, err)
						}
					} else {
						var problem *apiclient.HTTPError
						if !errors.As(err, &problem) || problem.Status != tc.status {
							t.Fatal("CLI rejected differently than direct HTTP", err)
						}
					}
					var persisted domain.Task
					if err := f.service.DB.View(t.Context(), func(tx *store.Tx) error { return tx.Get("task", original.ID, &persisted) }); err != nil || !reflect.DeepEqual(persisted, want) {
						t.Fatalf("CLI persisted different task: %+v %+v %v", persisted, want, err)
					}
				})
			}
		})
	}
}
