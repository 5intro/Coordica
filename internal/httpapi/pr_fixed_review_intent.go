package httpapi

import (
	"coordica/internal/app"
	"net/http"
)

func registerPRFixedReviewIntent(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	work := s.PRInspection
	mux.HandleFunc("GET /api/v1/pr-inspection/{id}/fixed-review-intent", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if e := testQueryKeys(r, "reviewer_node_id"); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.FixedReviewIntentStatus(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), r.URL.Query().Get("reviewer_node_id"))
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection/{id}/fixed-review-intent", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in app.PRFixedReviewIntentRequest
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.RecordFixedReviewIntent(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), r.PathValue("id"), in)
		respond(w, out, e)
	}))
}
