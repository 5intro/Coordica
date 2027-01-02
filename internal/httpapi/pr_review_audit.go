package httpapi

import (
	"coordica/internal/app"
	"coordica/internal/domain"
	"net/http"
	"strconv"
)

func registerPRReviewAudit(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	work := s.PRInspection
	mux.HandleFunc("GET /api/v1/pr-inspection/{id}/review-audit", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if e := testQueryKeys(r, "issue_before", "event_before"); e != nil {
			respond(w, nil, e)
			return
		}
		issue, event := int64(0), int64(0)
		for name, target := range map[string]*int64{"issue_before": &issue, "event_before": &event} {
			if raw := r.URL.Query().Get(name); raw != "" {
				n, e := strconv.ParseInt(raw, 10, 64)
				if e != nil || n < 0 {
					respond(w, nil, domain.Fail("invalid_input", "审查历史游标无效"))
					return
				}
				*target = n
			}
		}
		out, e := work.ReviewAudit(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), issue, event)
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection/{id}/human-review-request", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.PRReviewHumanRequestInput
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.RequestHumanReview(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), r.PathValue("id"), in)
		respond(w, out, e)
	}))
}
