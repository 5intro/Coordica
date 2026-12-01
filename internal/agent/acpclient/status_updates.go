package acpclient

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

var sessionInfoTimestamp = regexp.MustCompile(
	`^([0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{8})T([0-9]{2}:[0-9]{2}:[0-9]{2}|[0-9]{6})([.,][0-9]+)?(Z|[+-](?:[01][0-9]|2[0-3])(?::?[0-5][0-9])?)$`,
)

func validSessionInfoTimestamp(value string) bool {
	fields := sessionInfoTimestamp.FindStringSubmatch(value)
	if fields == nil {
		return false
	}
	// ACP v1 specifies ISO 8601, whose basic UTC offsets need no colon.
	// Normalize the accepted date, time and offset forms for calendar validation.
	date := strings.ReplaceAll(fields[1], "-", "")
	clock := strings.ReplaceAll(fields[2], ":", "") + fields[3]
	zone := strings.ReplaceAll(fields[4], ":", "")
	if len(zone) == 3 {
		zone += "00"
	}
	_, err := time.Parse("20060102T150405Z0700", date+"T"+clock+zone)
	return err == nil
}

// Session information can contain user text. Validate it on the wire without
// appending an update fact or retaining values. object already checks that
// _meta is an object or null and rejects duplicate keys recursively.
func discardSessionInfoUpdate(params, update map[string]json.RawMessage) error {
	for name := range params {
		if name != "sessionId" && name != "update" && name != "_meta" {
			return ErrProtocol
		}
	}
	for name, raw := range update {
		switch name {
		case "sessionUpdate", "_meta":
			continue
		case "title", "updatedAt":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				continue
			}
			var value string
			if json.Unmarshal(raw, &value) != nil {
				return ErrProtocol
			}
			if name == "updatedAt" && !validSessionInfoTimestamp(value) {
				return ErrProtocol
			}
		default:
			return ErrProtocol
		}
	}
	return nil
}

// Status declarations are validated inside the existing bounded frame, then
// discarded. Only their kind enters the metadata FIFO: no plan dispatch,
// command invocation, mode selection or permission follows from these reports.
func planUpdate(fields map[string]json.RawMessage) error {
	var entries []json.RawMessage
	if decode(fields, "entries", &entries, true) != nil {
		return ErrProtocol
	}
	for _, raw := range entries {
		entry, err := object(raw)
		if err != nil {
			return err
		}
		var content, priority, status string
		if decode(entry, "content", &content, true) != nil ||
			decode(entry, "priority", &priority, true) != nil || decode(entry, "status", &status, true) != nil {
			return ErrProtocol
		}
		if priority != "high" && priority != "medium" && priority != "low" {
			return ErrProtocol
		}
		if status != "pending" && status != "in_progress" && status != "completed" {
			return ErrProtocol
		}
	}
	return nil
}

func commandsUpdate(fields map[string]json.RawMessage) error {
	var commands []json.RawMessage
	if decode(fields, "availableCommands", &commands, true) != nil {
		return ErrProtocol
	}
	for _, raw := range commands {
		command, err := object(raw)
		if err != nil {
			return err
		}
		var name, description string
		if decode(command, "name", &name, true) != nil || decode(command, "description", &description, true) != nil {
			return ErrProtocol
		}
		if raw, exists := command["input"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			input, err := object(raw)
			if err != nil {
				return err
			}
			var hint string
			if decode(input, "hint", &hint, true) != nil {
				return ErrProtocol
			}
		}
	}
	return nil
}

func parseContextUsage(fields map[string]json.RawMessage) (*ContextUsage, error) {
	var usage ContextUsage
	if decode(fields, "used", &usage.Used, true) != nil || decode(fields, "size", &usage.Size, true) != nil {
		return nil, ErrProtocol
	}
	// The standard permits an optional, nullable cost. Validate its shape
	// without retaining billing data in the context window observation.
	if raw, exists := fields["cost"]; exists && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		cost, err := object(raw)
		var amount float64
		var currency string
		if err != nil || decode(cost, "amount", &amount, true) != nil || decode(cost, "currency", &currency, true) != nil {
			return nil, ErrProtocol
		}
	}
	return &usage, nil
}
