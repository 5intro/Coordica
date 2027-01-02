package httpapi

import (
	"coordica/internal/app"
	"net/http"
)

func registerPRPrincipalLedger(mux *http.ServeMux, s *Server) {
	if s.PRInspection == nil {
		return
	}
	work := s.PRInspection
	mux.HandleFunc("GET /api/v1/pr-inspection-principals/{node}", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if e := testQueryKeys(r, "card_id"); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.PrincipalLedgerStatus(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.PathValue("node"), r.URL.Query().Get("card_id"))
		respond(w, out, e)
	}))
	mux.HandleFunc("POST /api/v1/pr-inspection-principals/{node}", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		var in app.PRPrincipalLedgerRequest
		if e := decode(r, &in); e != nil {
			respond(w, nil, e)
			return
		}
		out, e := work.ChangePrincipalLedger(r.Context(), r.Context().Value(actorKey{}).(app.Actor), r.Header.Get("Idempotency-Key"), r.PathValue("node"), in)
		respond(w, out, e)
	}))
}
