package acpclient

import (
	"fmt"
	"os"
	"strings"
)

const claudePrivateAuth = "synthetic-claude-auth-private"

func (f claudeFixtureProcess) authStatusNotices() {
	f.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"_auth/status_update","params":{"authStatus":{
		"kind":"account","label":%q,"detail":%q,"account":{"email":%q,"organization":%q,"plan":%q},"vendor":{"source":%q}}}}`,
		claudePrivateAuth, claudePrivateAuth, claudePrivateAuth, claudePrivateAuth, claudePrivateAuth, claudePrivateAuth))
	f.send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"authenticated",
		"accounts":[{"label":%q,"email":%q,"organization":%q}],"_meta":{"fixture_ignored":%q}}}`,
		claudePrivateAuth, claudePrivateAuth, claudePrivateAuth, claudePrivateAuth))
	f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"future-state","accounts":[null,7]}}`)
	f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"unauthenticated"}}`)
}

func (f claudeFixtureProcess) authStatusScenario(scenario string) {
	switch scenario {
	case "auth-status-session-rejected":
		f.authStatusNotices()
		f.authStatusRejection(2, -32000)
	case "auth-status-session-disconnect":
		f.authStatusNotices()
		os.Exit(0)
	case "auth-status-prompt-rejected", "auth-status-prompt-forbidden", "auth-status-prompt-disconnect":
		f.configureSession()
		f.expectPrompt("4")
		f.textChunk(claudeFixtureFirstChunk)
		f.authStatusNotices()
		switch scenario {
		case "auth-status-prompt-disconnect":
			os.Exit(0)
		case "auth-status-prompt-forbidden":
			f.authStatusRejection(4, 403)
		default:
			f.authStatusRejection(4, -32000)
		}
	default:
		f.invalidAuthStatusFrame(scenario)
	}
}

func (f claudeFixtureProcess) authStatusRejection(id, code int) {
	f.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":%d,"message":"fixture refusal",
		"data":{"reason":"fixture-reason"}}}`, id, code))
}

func (f claudeFixtureProcess) invalidAuthStatusFrame(scenario string) {
	const status = `"method":"auth/status_update","params":{"state":"unauthenticated","_meta":{"private":"` + claudePrivateAuth + `"}}`
	switch scenario {
	case "auth-status-id":
		f.send(`{"jsonrpc":"2.0","id":null,` + status + `}`)
	case "auth-status-result-envelope":
		f.send(`{"jsonrpc":"2.0","result":{},` + status + `}`)
	case "auth-status-invalid-version":
		f.send(`{"jsonrpc":"1.0",` + status + `}`)
	case "auth-status-type":
		f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":7,"detail":"` + claudePrivateAuth + `"}}`)
	case "auth-status-missing-state":
		f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"detail":"` + claudePrivateAuth + `"}}`)
	case "auth-status-invalid-meta":
		f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"authenticated","_meta":"` + claudePrivateAuth + `"}}`)
	case "auth-status-legacy-shape":
		f.send(`{"jsonrpc":"2.0","method":"_auth/status_update","params":{"authStatus":{"kind":"none","detail":"` + claudePrivateAuth + `"}}}`)
	case "auth-status-duplicate-key":
		f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"authenticated","accounts":[{"label":"` +
			claudePrivateAuth + `","label":"duplicate"}]}}`)
	case "auth-status-unknown-method":
		f.send(`{"jsonrpc":"2.0","method":"auth/status_update_extra","params":{"state":"authenticated","detail":"` + claudePrivateAuth + `"}}`)
	case "auth-status-oversized":
		f.send(`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"authenticated","detail":"` +
			claudePrivateAuth + strings.Repeat("x", maxFrameBytes) + `"}}`)
	default:
		claudeFixtureFail("unknown scenario")
	}
}
