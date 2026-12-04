package nodeconsole

import (
	"context"
	"errors"
	"net/http"

	"coordica/internal/domain"
)

type DshResultsReader func(context.Context) (DshResults, error)

type DshResults struct {
	NodeID            string          `json:"node_id"`
	BindingID         string          `json:"binding_id"`
	TaskID            string          `json:"task_id"`
	RunID             string          `json:"run_id"`
	BindingGeneration int64           `json:"binding_generation"`
	State             string          `json:"binding_state"`
	Outcome           string          `json:"outcome"`
	Turns             []DshTurnResult `json:"turns"`
}

type DshTurnResult struct {
	Ordinal           int    `json:"ordinal"`
	BindingGeneration int64  `json:"binding_generation"`
	OpenCommandID     string `json:"open_command_id"`
	ReleaseCommandID  string `json:"release_command_id,omitempty"`
	RequestID         uint64 `json:"native_request_id,omitempty"`
	Status            string `json:"status"`
}

func (s *Server) dshResults(w http.ResponseWriter, r *http.Request) {
	result, err := s.DshResults(r.Context())
	if err == nil {
		respond(w, http.StatusOK, result)
		return
	}
	var problemDetail *domain.Error
	if errors.As(err, &problemDetail) {
		switch problemDetail.Code {
		case "forbidden":
			problem(w, http.StatusForbidden, "forbidden", "当前配对无权读取此 DSH 回执")
			return
		case "conflict":
			problem(w, http.StatusConflict, "conflict", "无法核验本机 DSH 回执")
			return
		}
	}
	upstreamProblem(w, err)
}
