package appserver

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestThreadReadIdentityRequiresExactFieldNames(t *testing.T) {
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"Thread":{"id":"target"}}`),
		json.RawMessage(`{"thread":{"id":"target"},"Thread":{"id":"target"}}`),
		json.RawMessage(`{"thread":{"ID":"target"}}`),
		json.RawMessage(`{"thread":{"id":"target","Id":"other"}}`),
	} {
		if got, err := threadID(exactResultObject(raw, "thread")["thread"]); got != "" || !errors.Is(err, ErrProtocol) {
			t.Fatalf("invalid identity spelling accepted: %v %q (%v)", raw, got, err)
		}
	}
	raw := json.RawMessage(`{"thread":{"id":"target","turns":[]}}`)
	if got, err := threadID(exactResultObject(raw, "thread")["thread"]); got != "target" || err != nil {
		t.Fatalf("valid identity lost: %q (%v)", got, err)
	}
}
