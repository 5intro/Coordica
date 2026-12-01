package acpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type claudeNativeModelReply struct {
	Input string
	Text  string
	Hold  bool
}

type claudeNativeModel struct {
	*httptest.Server
	replies      []claudeNativeModelReply
	done         chan struct{}
	mu           sync.Mutex
	requests     []string
	conversation []string
}

// newClaudeNativeModel starts a synthetic Messages API on loopback. It never
// uses an account or forwards traffic. Requests records JSON bodies only.
func newClaudeNativeModel(t testing.TB, replies []claudeNativeModelReply) *claudeNativeModel {
	t.Helper()
	model := &claudeNativeModel{
		replies: append([]claudeNativeModelReply(nil), replies...), done: make(chan struct{}),
	}
	model.Server = httptest.NewServer(http.HandlerFunc(model.serve))
	t.Cleanup(func() {
		close(model.done)
		model.Close()
	})
	return model
}

func (m *claudeNativeModel) Requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.requests...)
}

func (m *claudeNativeModel) ConversationRequests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.conversation...)
}

type claudeNativeMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func (m claudeNativeMessage) texts() []string {
	var text string
	if json.Unmarshal(m.Content, &text) == nil {
		return []string{text}
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(m.Content, &blocks) != nil {
		return nil
	}
	var result []string
	for _, block := range blocks {
		if block.Type == "text" {
			result = append(result, block.Text)
		}
	}
	return result
}

type claudeNativeMessagesRequest struct {
	Model    string                `json:"model"`
	Stream   bool                  `json:"stream"`
	Messages []claudeNativeMessage `json:"messages"`
}

func (m *claudeNativeModel) selectReply(input claudeNativeMessagesRequest, raw string) (int, claudeNativeModelReply) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, raw)
	index := len(m.conversation)
	if len(m.replies) > 0 && m.replies[0].Input != "" {
		target := -1
		for i := len(input.Messages) - 1; i >= 0; i-- {
			if input.Messages[i].Role != "user" {
				continue
			}
			for _, text := range input.Messages[i].texts() {
				for j, planned := range m.replies {
					if text == planned.Input {
						target = j
					}
				}
			}
			break
		}
		if target < 0 {
			// Auxiliary provider calls use a distinct synthetic response and
			// remain in the all-requests snapshot used for the no-replay fence.
			return -1, claudeNativeModelReply{Text: `{"title":"Offline acceptance"}`}
		}
		if target != index {
			m.conversation = append(m.conversation, raw)
			return -2, claudeNativeModelReply{}
		}
	}
	m.conversation = append(m.conversation, raw)
	if index >= len(m.replies) {
		return -2, claudeNativeModelReply{}
	}
	return index, m.replies[index]
}

func (m *claudeNativeModel) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	switch r.URL.Path {
	case "/v1/messages/count_tokens":
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"input_tokens":1}`)
	case "/v1/messages":
		m.serveMessages(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (m *claudeNativeModel) serveMessages(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	var input claudeNativeMessagesRequest
	if err != nil || json.Unmarshal(raw, &input) != nil || input.Model == "" {
		http.Error(w, "invalid synthetic Messages request", http.StatusBadRequest)
		return
	}
	index, reply := m.selectReply(input, string(raw))
	if index == -2 {
		http.Error(w, "unexpected synthetic Messages request", http.StatusBadRequest)
		return
	}
	if index == -1 && !input.Stream {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_coordica_auxiliary", "type": "message", "role": "assistant",
			"model": input.Model, "content": []map[string]string{{"type": "text", "text": reply.Text}}, "stop_reason": "end_turn",
			"usage": map[string]int{"input_tokens": 1, "output_tokens": 1}})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(kind string, fields map[string]any) {
		fields["type"] = kind
		data, _ := json.Marshal(fields)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
	}
	event("message_start", map[string]any{"message": map[string]any{
		"id": fmt.Sprintf("msg_coordica_fixture_%d", index+1), "type": "message", "role": "assistant",
		"model": input.Model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil,
		"usage": map[string]int{"input_tokens": 1, "output_tokens": 0},
	}})
	event("content_block_start", map[string]any{"index": 0, "content_block": map[string]string{"type": "text", "text": ""}})
	event("content_block_delta", map[string]any{"index": 0, "delta": map[string]string{"type": "text_delta", "text": reply.Text}})
	if reply.Hold {
		if http.NewResponseController(w).Flush() == nil {
			select {
			case <-r.Context().Done():
			case <-m.done:
			}
		}
		return
	}
	event("content_block_stop", map[string]any{"index": 0})
	event("message_delta", map[string]any{
		"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil},
		"usage": map[string]int{"output_tokens": 1},
	})
	event("message_stop", map[string]any{})
}

func TestClaudeNativeModelServicesSyntheticRoutes(t *testing.T) {
	model := newClaudeNativeModel(t, []claudeNativeModelReply{{Text: "first"}, {Text: "second"}})
	const message = `{"model":"claude-sonnet-4-5","messages":[]}`
	call := func(method, path string, status int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, model.URL+path, strings.NewReader(message))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("x-api-key", "synthetic-private-header")
		res, err := model.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("unexpected synthetic route status %d: %v", res.StatusCode, err)
		}
		return string(body)
	}
	call(http.MethodGet, "/v1/messages", http.StatusNotFound)
	call(http.MethodPost, "/v1/messages/unmatched", http.StatusNotFound)
	if got := call(http.MethodPost, "/v1/messages/count_tokens?beta=true", http.StatusOK); got != `{"input_tokens":1}` {
		t.Fatal("wrong count_tokens response")
	}
	for _, marker := range []string{"first", "second"} {
		body := call(http.MethodPost, "/v1/messages?beta=true", http.StatusOK)
		if !strings.Contains(body, `"text":"`+marker+`"`) || strings.Count(body, `"stop_reason":"end_turn"`) != 1 {
			t.Fatal("synthetic reply omitted its text or terminal")
		}
	}
	recorded := model.Requests()
	if len(recorded) != 2 || recorded[0] != message || recorded[1] != message {
		t.Fatal("recorded anything beyond precisely two Messages JSON bodies")
	}
	recorded[0] = ""
	if model.Requests()[0] != message {
		t.Fatal("a caller changed the server's recorded requests")
	}
	call(http.MethodPost, "/v1/messages", http.StatusBadRequest)
	if len(model.Requests()) != 3 {
		t.Fatal("unexpected extra Messages request was not counted")
	}
}

func TestClaudeNativeModelCanHoldAfterFlushingText(t *testing.T) {
	model := newClaudeNativeModel(t, []claudeNativeModelReply{{Text: "held output", Hold: true}})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, model.URL+"/v1/messages", strings.NewReader(`{"model":"fixture"}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := model.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() && !strings.Contains(lines.Text(), `"text":"held output"`) {
	}
	if !strings.Contains(lines.Text(), `"text":"held output"`) {
		t.Fatal("held text was not flushed before the request ended")
	}
	cancel()
	for lines.Scan() {
		if strings.Contains(lines.Text(), "end_turn") || strings.Contains(lines.Text(), "message_stop") {
			t.Fatal("held reply unexpectedly emitted a terminal event")
		}
	}
	if len(model.Requests()) != 1 {
		t.Fatal("held reply did not consume exactly one Messages request")
	}
}
