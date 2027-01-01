package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"coordica/internal/domain"
)

func TestNodeExecutionPagesBoundedAndComplete(t *testing.T) {
	var records []domain.TestExecution
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 1500; i++ {
		at := now.Add(-time.Duration(i/2) * time.Second)
		v := domain.TestExecution{ID: fmt.Sprintf("delivery:%04d", i), NodeID: "mine", TaskID: "task", RunID: "run", CompletedAt: &at}
		for j := 0; j < 32; j++ {
			v.Checks = append(v.Checks, domain.CheckResult{Name: strings.Repeat("x", 128), Passed: true})
		}
		records = append(records, v)
	}
	seen := map[string]bool{}
	next := ""
	for {
		out := domain.NodeTestExecutionsPage{Executions: []domain.TestExecution{}}
		c, err := domain.ParseTestExecutionCursor(next)
		if err != nil {
			t.Fatal(err)
		}
		if err = fillNodeExecutionPage(&out, records, c); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(out)
		if len(raw) > domain.MaxNodeTestExecutionPageBytes || len(out.Executions) > domain.MaxNodeTestExecutions {
			t.Fatal("page exceeds bounds")
		}
		for _, v := range out.Executions {
			if seen[v.ID] {
				t.Fatal("duplicate", v.ID)
			}
			seen[v.ID] = true
		}
		if out.NextCursor == "" {
			break
		}
		if out.NextCursor == next {
			t.Fatal("no progress")
		}
		next = out.NextCursor
	}
	if len(seen) != 1500 {
		t.Fatal("history lost", len(seen))
	}
}
