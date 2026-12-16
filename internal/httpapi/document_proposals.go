package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"unicode/utf8"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/jsoninput"
)

// The console reviews proposals created by the application. There is no
// transport here for supplying document text, generating or delegating work.
func registerDocumentReviews(mux *http.ServeMux, s *Server) {
	reviews := app.DocumentReviews{Service: s.Service}
	mux.HandleFunc("GET /api/v1/documents/proposals", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.ContentLength != 0 {
			respond(w, nil, domain.Fail("invalid_input", "文档提案列表不接受额外参数"))
			return
		}
		out, err := reviews.Read(r.Context(), r.Context().Value(actorKey{}).(app.Actor))
		respond(w, out, err)
	}))
	mux.HandleFunc("POST /api/v1/documents/proposals/decide", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.DocumentProposalDecisionRequest
		if err := decodeDocumentDecision(r, &in); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := reviews.Decide(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), in)
		respond(w, out, err)
	}))
}

func decodeDocumentDecision(r *http.Request, in *domain.DocumentProposalDecisionRequest) error {
	defer r.Body.Close()
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	// Check exact keys before Go's case-insensitive struct matching can turn
	// an additional field into a second value for a reviewed decision.
	keys := []string{"project_id", "proposal_id", "expected_version", "digest", "action"}
	var fields map[string]json.RawMessage
	if r.URL.RawQuery != "" || err != nil || len(raw) > limit || !utf8.Valid(raw) ||
		jsoninput.Decode(raw, &fields, limit) != nil || len(fields) != len(keys) {
		return domain.Fail("invalid_input", "文档提案决定请求无效")
	}
	for _, key := range keys {
		if fields[key] == nil {
			return domain.Fail("invalid_input", "文档提案决定字段不完整")
		}
	}
	if err := json.Unmarshal(raw, in); err != nil {
		return domain.Fail("invalid_input", "文档提案决定字段无效")
	}
	return nil
}
