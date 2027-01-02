package httpapi

import (
	"coordica/internal/app"
	"coordica/internal/domain"
	"net/http"
)

func registerPRExternalReviewPreview(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	mux.HandleFunc("POST /api/v1/pr-inspection/{id}/independent-review-preview", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.PRExternalReviewPreviewRequest
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := s.PRInspection.ExternalReviewPreview(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), in)
		respond(w, out, e)
	}))
}
