package acpclient

import "encoding/json"

// Authentication notices describe a connection. Only a correlated response
// resolves an operation. Discard identity and display data at the wire boundary.
func (p *Peer) discardClaudeAuthStatus(method string, raw json.RawMessage) error {
	p.mu.Lock()
	initialized := p.info.ProtocolVersion == 1
	p.mu.Unlock()
	if !initialized {
		return ErrProtocol
	}
	params, err := object(raw)
	if err != nil {
		return err
	}
	if method == "auth/status_update" {
		// The ACP draft permits future string states. None grant authority.
		var state string
		return decode(params, "state", &state, true)
	}

	status, err := object(params["authStatus"])
	if err != nil {
		return err
	}
	var kind, label string
	if decode(status, "kind", &kind, true) != nil || decode(status, "label", &label, true) != nil {
		return ErrProtocol
	}
	switch kind {
	case "account", "api_key", "gateway", "external", "none":
		return nil
	default:
		return ErrProtocol
	}
}
