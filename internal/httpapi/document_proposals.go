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

// Only the local Owner can request generation from a pinned source or decide
// on a proposal. Neither request accepts document text or an executor.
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
	mux.HandleFunc("POST /api/v1/documents/proposals/generate", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.DocumentGenerationRequest
		if err := decodeDocumentRequest(r, &in, "project_id", "goal_version", "authorization_version", "automation_version",
			"baseline_version", "baseline_digest", "base_document_version", "source"); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := reviews.Generate(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), in)
		respond(w, out, err)
	}))
	mux.HandleFunc("POST /api/v1/documents/proposals/share", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.DocumentShareRequest
		if err := decodeDocumentRequest(r, &in, "project_id", "document_id", "document_version", "digest", "node_id", "expected_version", "action"); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := reviews.Share(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), in)
		respond(w, out, err)
	}))
	mux.HandleFunc("POST /api/v1/documents/proposals/decide", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.DocumentProposalDecisionRequest
		if err := decodeDocumentRequest(r, &in, "project_id", "proposal_id", "expected_version", "digest", "action"); err != nil {
			respond(w, nil, err)
			return
		}
		out, err := reviews.Decide(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), in)
		respond(w, out, err)
	}))
}

func decodeDocumentRequest(r *http.Request, in any, keys ...string) error {
	defer r.Body.Close()
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	// Check exact keys before Go's case-insensitive struct matching can turn
	// an additional field into a second value for a version or decision.
	var fields map[string]json.RawMessage
	if r.URL.RawQuery != "" || err != nil || len(raw) > limit || !utf8.Valid(raw) ||
		jsoninput.Decode(raw, &fields, limit) != nil || !exactDocumentKeys(fields, keys...) {
		return domain.Fail("invalid_input", "文档提案请求无效")
	}
	if source, ok := fields["source"]; ok {
		var ref map[string]json.RawMessage
		if json.Unmarshal(source, &ref) != nil {
			return domain.Fail("invalid_input", "文档提案来源无效")
		}
		// These optional WorkReference fields are still decoded into in and
		// compared to the authoritative reference by the application.
		delete(ref, "authorization_version")
		delete(ref, "generation")
		if !exactDocumentKeys(ref, "kind", "id", "version", "revision", "stamp") {
			return domain.Fail("invalid_input", "文档提案来源字段无效")
		}
	}
	if err := json.Unmarshal(raw, in); err != nil {
		return domain.Fail("invalid_input", "文档提案字段无效")
	}
	return nil
}

func exactDocumentKeys(fields map[string]json.RawMessage, keys ...string) bool {
	if len(fields) != len(keys) {
		return false
	}
	for _, key := range keys {
		if fields[key] == nil {
			return false
		}
	}
	return true
}
