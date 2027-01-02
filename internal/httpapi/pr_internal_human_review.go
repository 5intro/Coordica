package httpapi

import (
	"coordica/internal/app"
	"coordica/internal/domain"
	"net/http"
	"strconv"
)

func registerPRInternalHumanReview(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	work := s.PRInspection
	mux.HandleFunc("GET /api/v1/pr-inspection/{id}/internal-human-review", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if e := testQueryKeys(r, "before"); e != nil {
			respond(w, nil, e)
			return
		}
		before := int64(0)
		if raw := r.URL.Query().Get("before"); raw != "" {
			var e error
			before, e = strconv.ParseInt(raw, 10, 64)
			if e != nil || before < 0 {
				respond(w, nil, domain.Fail("invalid_input", "历史游标无效"))
				return
			}
		}
		out, e := work.InternalHumanReviewStatus(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), before)
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection/{id}/internal-human-review", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in app.PRInternalHumanReviewInput
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.RecordInternalHumanReview(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), r.PathValue("id"), in)
		respond(w, out, e)
	}))
}
