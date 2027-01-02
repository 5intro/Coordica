package httpapi

import (
	"coordica/internal/app"
	"coordica/internal/domain"
	"net/http"
)

// Call from the Owner-listener PR inspection registration. This surface does
// not issue grants or create execution, review, publication or repair work.
func registerPRMaterial(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	mux.HandleFunc("POST /api/v1/pr-inspection/{id}/material", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in domain.PRMaterialRequest
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := s.PRInspection.PrepareMaterial(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), in)
		respond(w, out, e)
	}))
}
