package appserver

import (
	"errors"
	"testing"
)

func TestOfficialNotificationTimestampIsDiscardedAfterValidation(t *testing.T) {
	const warning = `{"summary":"Codex could not find bubblewrap on PATH. Install bubblewrap with your OS package manager. ` +
		`See the sandbox prerequisites: https://developers.openai.com/codex/concepts/sandboxing#prerequisites. ` +
		`Codex will use the bundled bubblewrap in the meantime.","details":null}`
	notifications := []struct{ raw, method, params string }{
		{
			`{"method":"configWarning","params":` + warning + `,"emittedAtMs":1700000000000}`,
			"configWarning", warning,
		},
		{`{"method":"item/completed","params":{},"emittedAtMs":9223372036854775807}`, "item/completed", `{}`},
		{`{"method":"turn/completed","params":{},"emittedAtMs":-9223372036854775808}`, "turn/completed", `{}`},
		{`{"method":"configWarning","params":{}}`, "configWarning", `{}`},
	}
	peer := &Peer{events: make(chan Frame, len(notifications))}
	for _, tc := range notifications {
		if err := peer.receive([]byte(tc.raw)); err != nil {
			t.Fatalf("receive %s: %v", tc.method, err)
		}
	}
	if len(peer.events) != len(notifications) {
		t.Fatalf("delivered %d of %d notifications", len(peer.events), len(notifications))
	}
	for _, want := range notifications {
		if got := <-peer.Events(); got.Method != want.method || string(got.Params) != want.params || got.ID != nil {
			t.Fatalf("unexpected notification or delivery order: %+v", got)
		}
	}
}

func TestNotificationTimestampRejectsInvalidWireForms(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"null", `{"method":"configWarning","emittedAtMs":null}`},
		{"string", `{"method":"configWarning","emittedAtMs":"1"}`},
		{"fraction", `{"method":"configWarning","emittedAtMs":1.0}`},
		{"exponent", `{"method":"configWarning","emittedAtMs":1e3}`},
		{"overflow", `{"method":"configWarning","emittedAtMs":9223372036854775808}`},
		{"unknown member", `{"method":"configWarning","emittedAtMs":1,"cursor":1}`},
		{"duplicate", `{"method":"configWarning","emittedAtMs":1,"emittedAtMs":2}`},
		{"nested duplicate", `{"method":"configWarning","params":{"summary":1,"summary":2},"emittedAtMs":1}`},
		{"case alias", `{"method":"configWarning","EmittedAtMs":1}`},
		{"duplicate alias", `{"method":"configWarning","emittedAtMs":1,"EmittedAtMs":2}`},
		{"request", `{"id":"approval","method":"item/fileChange/requestApproval","params":{},"emittedAtMs":1}`},
		{"null ID", `{"id":null,"method":"configWarning","emittedAtMs":1}`},
		{"result", `{"id":"pending","result":{},"emittedAtMs":1}`},
		{"error", `{"id":"pending","error":{"code":-1,"message":"failed"},"emittedAtMs":1}`},
		{"mixed result", `{"method":"configWarning","result":null,"emittedAtMs":1}`},
		{"mixed error", `{"method":"configWarning","error":null,"emittedAtMs":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := make(chan response, 1)
			peer := &Peer{events: make(chan Frame, 1), native: map[string]nativeRequest{},
				waiters: map[string]chan response{"s:pending": pending}}
			if err := peer.receive([]byte(tc.raw)); !errors.Is(err, ErrProtocol) {
				t.Fatalf("receive = %v, want ErrProtocol", err)
			}
			if len(peer.events) != 0 || len(peer.native) != 0 || peer.waiters["s:pending"] != pending || len(pending) != 0 {
				t.Fatal("invalid frame changed notification, approval or response state")
			}
		})
	}
}
