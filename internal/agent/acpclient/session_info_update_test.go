package acpclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Synthetic session metadata matching the Claude ACP 0.113.0 wire shape.
const sessionInfoPrivate = "private-session-info-payload"
const syntheticSessionInfo = `{"sessionUpdate":"session_info_update","title":"` + sessionInfoPrivate + `","updatedAt":"2024-01-02T08:43:00.123Z"}`

func TestSessionInfoUpdateWireShape(t *testing.T) {
	const kind = `"sessionUpdate":"session_info_update"`
	for _, tc := range []struct {
		name, update, paramsTail string
		want                     error
	}{
		{"reported-shape", syntheticSessionInfo, "", nil},
		{"omitted", "{" + kind + "}", "", nil},
		{"clear", "{" + kind + `,"title":null,"updatedAt":null,"_meta":null}`, `,"_meta":null`, nil},
		{"partial-offset", "{" + kind + `,"updatedAt":"2024-01-02T10:30:00+02:00"}`, "", nil},
		{"basic-offset", "{" + kind + `,"updatedAt":"2024-01-02T08:43:00+0000"}`, "", nil},
		{"basic-calendar", "{" + kind + `,"updatedAt":"20240102T034300,123-05"}`, "", nil},
		{"opaque-meta", "{" + kind + `,"_meta":{"stopReason":"end_turn","choice":"allow"}}`, `,"_meta":{"state":"authenticated"}`, nil},
		{"title-type", "{" + kind + `,"title":["` + sessionInfoPrivate + `"]}`, "", ErrProtocol},
		{"time-type", "{" + kind + `,"updatedAt":12}`, "", ErrProtocol},
		{"time-value", "{" + kind + `,"updatedAt":"` + sessionInfoPrivate + `"}`, "", ErrProtocol},
		{"time-date", "{" + kind + `,"updatedAt":"2024-02-30T08:00:00Z"}`, "", ErrProtocol},
		{"time-zone", "{" + kind + `,"updatedAt":"2024-01-02T08:00:00+24:00"}`, "", ErrProtocol},
		{"update-meta-type", "{" + kind + `,"_meta":[]}`, "", ErrProtocol},
		{"params-meta-type", syntheticSessionInfo, `,"_meta":"` + sessionInfoPrivate + `"`, ErrProtocol},
		{"duplicate", "{" + kind + `,"_meta":{"nested":{"x":1,"x":2}}}`, "", ErrProtocol},
		{"unknown-update-field", "{" + kind + `,"stopReason":"end_turn"}`, "", ErrProtocol},
		{"unknown-param", syntheticSessionInfo, `,"result":{}`, ErrProtocol},
		{"other-update-kind", `{"sessionUpdate":"session_info_updated"}`, "", ErrUnsupportedUpdate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture, err := newUpdateCapture()
			if err != nil {
				t.Fatal(err)
			}
			peer := &Peer{sessionReady: true, sessionID: "s", updates: capture}
			err = peer.receive(sessionInfoFrame("s", tc.update, tc.paramsTail))
			if !errors.Is(err, tc.want) || capture.observed != 0 || len(capture.facts) != 0 {
				t.Fatal("unexpected validation or retained fact:", err)
			}
			assertSessionInfoPrivate(t, capture.facts, err)
		})
	}
}

func TestSessionInfoUpdateRejectionsAndMissingTerminal(t *testing.T) {
	for _, tc := range []struct {
		name, gap string
		want      error
	}{
		{"wrong-session", "session_mismatch", ErrProtocol},
		{"bad-title", "protocol_error", ErrProtocol},
		{"with-id", "unsupported_callback", ErrUnsupportedUpdate},
		{"no-terminal", "transport_lost", ErrDisconnected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer, session, journal := statusFixture(t, "session-info-"+tc.name)
			result, err := session.PromptText(t.Context(), "explicit prompt")
			var failure *PromptError
			if !errors.Is(err, ErrOutcomeUnknown) || !errors.Is(err, tc.want) ||
				!errors.As(err, &failure) || !failure.Process.TreeStopped || result.Evidence != "" || result.StopReason != "" {
				t.Fatal("metadata was treated as a terminal or lost shutdown evidence:", result, err)
			}
			updates, readErr := session.Updates()
			if readErr != nil || !updates.Gap || updates.Reason != tc.gap || len(updates.Facts) != 0 || updates.ObservedThrough != 0 {
				t.Fatal("metadata entered capture or lost diagnostics:", updates, readErr)
			}
			assertSessionInfoPrivate(t, updates, err)
			assertSessionInfoPrivate(t, updates, peer.Err())
			assertStatusJournal(t, journal, "initialize", "session/new", "session/prompt")
		})
	}
}

func sessionInfoFrame(sessionID, update, paramsTail string) []byte {
	return fmt.Appendf(nil, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s%s}}`,
		sessionID, update, paramsTail)
}

func sessionInfoPromptFixture(kind string) {
	switch kind {
	case "wrong-session":
		fmt.Println(string(sessionInfoFrame("other-session", syntheticSessionInfo, "")))
	case "bad-title":
		fmt.Println(string(sessionInfoFrame("native-session",
			`{"sessionUpdate":"session_info_update","title":{"content":"`+sessionInfoPrivate+`"}}`, "")))
	case "with-id":
		frame := sessionInfoFrame("native-session", syntheticSessionInfo, "")
		fmt.Printf("%s,\"id\":3}\n", frame[:len(frame)-1])
	case "no-terminal":
		fmt.Println(string(sessionInfoFrame("native-session", syntheticSessionInfo, "")))
		os.Exit(0)
	default:
		os.Exit(18)
	}
}

func assertSessionInfoPrivate(t *testing.T, retained any, err error) {
	t.Helper()
	raw, marshalErr := json.Marshal(retained)
	if marshalErr != nil || strings.Contains(string(raw), sessionInfoPrivate) ||
		(err != nil && strings.Contains(err.Error(), sessionInfoPrivate)) {
		t.Fatal("session info payload left the wire boundary")
	}
}
