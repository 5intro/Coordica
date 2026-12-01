package acpclient

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestUsageUpdateRetainsOnlyContextWindowCounts(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		want          ContextUsage
	}{
		{"zero", `"used":0,"size":0`, ContextUsage{}},
		{"used-exceeds-capacity", `"used":21,"size":20,"cost":null`, ContextUsage{21, 20}},
		{"uint64-and-optional-cost", `"used":18446744073709551615,"size":200,"cost":{"amount":0.125,"currency":"private-unit"},` +
			`"_meta":{"label":"private-metadata"}`, ContextUsage{^uint64(0), 200}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fact, err := statusShape([]byte(`{"sessionUpdate":"usage_update",` + tc.payload + `}`))
			if err != nil || fact.Kind != "usage_update" || fact.Usage == nil || *fact.Usage != tc.want ||
				fact.ToolCallID != "" || fact.State != "" || fact.TextBytes != 0 || fact.ConfigVersion != 0 {
				t.Fatalf("unexpected context usage observation: %+v %v", fact, err)
			}
			data, err := json.Marshal(fact)
			if err != nil || strings.Contains(string(data), "private-") {
				t.Fatalf("optional private usage data was retained: %v", err)
			}
		})
	}
}

func TestMalformedUsageUpdateIsProtocolError(t *testing.T) {
	for _, tc := range []struct{ name, payload string }{
		{"missing-used", `"size":1`},
		{"missing-size", `"used":1`},
		{"null-count", `"used":1,"size":null`},
		{"negative-count", `"used":-1,"size":1`},
		{"fractional-count", `"used":1,"size":1.5`},
		{"overflow", `"used":1,"size":18446744073709551616`},
		{"string-count", `"used":"1","size":1`},
		{"duplicate", `"used":0,"used":1,"size":1`},
		{"cost-array", `"used":1,"size":1,"cost":[]`},
		{"missing-cost-amount", `"used":1,"size":1,"cost":{"currency":"credits"}`},
		{"invalid-cost-amount", `"used":1,"size":1,"cost":{"amount":"1","currency":"credits"}`},
		{"missing-cost-currency", `"used":1,"size":1,"cost":{"amount":1}`},
		{"null-cost-currency", `"used":1,"size":1,"cost":{"amount":1,"currency":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fact, err := statusShape([]byte(`{"sessionUpdate":"usage_update",` + tc.payload + `}`))
			if !errors.Is(err, ErrProtocol) || fact.Usage != nil {
				t.Fatalf("malformed usage became an observation: %+v %v", fact, err)
			}
		})
	}
}
