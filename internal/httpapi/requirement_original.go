package httpapi

import (
	"io"
	"net/http"
	"unicode/utf8"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/jsoninput"
)

func registerRequirementOriginals(mux *http.ServeMux, s *Server) {
	originals := app.RequirementOriginals{Service: s.Service}
	mux.HandleFunc("POST /api/v1/requirements/import", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		// Includes the editable text (possibly JSON-escaped) and base64 file.
		const limit = 512 << 10
		defer r.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		var in domain.RequirementImport
		if err != nil || len(raw) > limit || !utf8.Valid(raw) || jsoninput.Decode(raw, &in, limit) != nil {
			respond(w, nil, domain.Fail("invalid_input", "规划书导入请求无效或过大"))
			return
		}
		out, err := originals.Import(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), in)
		respond(w, out, err)
	}))
	mux.HandleFunc("GET /api/v1/requirements/{id}/original", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		out, err := originals.Read(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"))
		respond(w, out, err)
	}))
}
