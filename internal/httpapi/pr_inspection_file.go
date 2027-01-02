package httpapi

import (
	"coordica/internal/app"
	"coordica/internal/domain"
	"net/http"
	"strconv"
)

func registerPRInspectionFile(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/pr-inspection/{id}/file", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if e := testQueryKeys(r, "head", "base", "path", "version"); e != nil {
			respond(w, nil, e)
			return
		}
		version, e := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
		if e != nil || version <= 0 {
			respond(w, nil, domain.Fail("invalid_input", "需要当前 PR 卡片版本"))
			return
		}
		q := r.URL.Query()
		out, e := s.PRInspection.FilePreview(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), q.Get("path"), q.Get("head"), q.Get("base"), version)
		respond(w, out, e)
	}))
}
