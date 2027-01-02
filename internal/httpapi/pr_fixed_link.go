package httpapi

import (
	"coordica/internal/app"
	"coordica/internal/domain"
	"net/http"
)

func registerPRFixedLink(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	work := s.PRInspection
	mux.HandleFunc("GET /api/v1/pr-inspection/{id}/fixed-link", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		out, e := work.FixedCandidateLink(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"))
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection/{id}/fixed-link", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.PRFixedCandidateLinkRequest
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.ConfirmFixedCandidateLink(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), r.PathValue("id"), in)
		respond(w, out, e)
	}))
}
