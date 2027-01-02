package httpapi

import (
	"coordica/internal/app"
	"coordica/internal/domain"
	"net/http"
	"strconv"
)

func registerPRInspection(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	work := s.PRInspection
	registerPRInspectionFile(mux, s)
	registerPRReviewAudit(mux, s)
	registerPRInternalHumanReview(mux, s)
	registerPRPrincipalLedger(mux, s)
	registerPRFixedReviewIntent(mux, s)
	mux.HandleFunc("GET /api/v1/pr-inspection", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		out, e := work.Status(r.Context(), r.Context().Value(actorKey{}).(app.Actor))
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection/settings", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.PRInspectionSettings
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.Configure(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), in)
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection/check", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ExpectedVersion int64 `json:"expected_version"`
		}
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.CheckNow(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), in.ExpectedVersion)
		respond(w, out, e)
	}))
	mux.HandleFunc("GET /api/v1/pr-inspection/{id}", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if e := testQueryKeys(r, "round_before", "binding_before"); e != nil {
			respond(w, nil, e)
			return
		}
		round, binding := int64(0), int64(0)
		for key, target := range map[string]*int64{"round_before": &round, "binding_before": &binding} {
			if raw := r.URL.Query().Get(key); raw != "" {
				n, e := strconv.ParseInt(raw, 10, 64)
				if e != nil || n < 0 {
					respond(w, nil, domain.Fail("invalid_input", "历史游标无效"))
					return
				}
				*target = n
			}
		}
		out, e := work.HistoryPage(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), round, binding)
		respond(w, out, e)
	}))
	mux.HandleFunc("GET /api/v1/pr-inspection/{id}/node-observations", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if e := testQueryKeys(r, "before"); e != nil {
			respond(w, nil, e)
			return
		}
		before := int64(0)
		if raw := r.URL.Query().Get("before"); raw != "" {
			n, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || n < 0 {
				respond(w, nil, domain.Fail("invalid_input", "历史游标无效"))
				return
			}
			before = n
		}
		out, e := work.NodePatrolHistory(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"), before)
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection/{id}/bind", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in domain.PRInspectionBindingRequest
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.Bind(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), r.PathValue("id"), in)
		respond(w, out, e)
	}))
	registerPRFixedLink(mux, s)
}
