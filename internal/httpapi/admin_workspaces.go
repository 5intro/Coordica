package httpapi

import (
	"net/http"

	"coordica/internal/app"
	"coordica/internal/domain"
)

// The loopback-only extension point keeps workspace-specific transports out
// of the legacy dispatcher. Each workspace still calls shared app use cases.
func registerAdminWorkspaces(mux *http.ServeMux, s *Server) {
	registerLeaderActivity(mux, s)
	registerTestCatalog(mux, s)
	registerRequirementOriginals(mux, s)
	registerDocumentReviews(mux, s)
	mux.HandleFunc("GET /api/v1/audit/command-reviews/{id}", s.auth("owner", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.ContentLength != 0 {
			respond(w, nil, domain.Fail("invalid_input", "命令审批回执只按原请求编号查询"))
			return
		}
		events, err := app.ReadCommandReviewAudit(r.Context(), s.Service, r.Context().Value(actorKey{}).(app.Actor), r.PathValue("id"))
		respond(w, events, err)
	}))
}
