package nodeconsole

import (
	"context"
	"coordica/internal/jsoninput"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"coordica/internal/domain"
)

type DSHCLIConfigurator interface {
	DSHCLIStatus() domain.LocalDSHCLIStatus
	RequestDSHCLIChange(context.Context, string) (domain.LocalDSHCLIStatus, error)
}

func (s *Server) dshCLIStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" || r.ContentLength != 0 {
		problem(w, http.StatusBadRequest, "invalid_input", "本机 CLI 状态不接受参数")
		return
	}
	respond(w, http.StatusOK, s.DSHCLI.DSHCLIStatus())
}
func (s *Server) dshCLIChange(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		problem(w, http.StatusUnsupportedMediaType, "invalid_input", "CLI 设置需要 JSON")
		return
	}
	if r.Header.Get("Origin") == "" && r.Header.Get("X-Coordica-Local") != "1" {
		problem(w, http.StatusForbidden, "forbidden", "请从本机页面调整 CLI 设置")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, http.StatusBadRequest, "invalid_input", "CLI 设置不接受 URL 参数")
		return
	}
	// Exact single key; null, aliases, duplicate keys and omission never clear
	// a persisted executable. The path itself is never trimmed.
	defer r.Body.Close()
	const max = 16 << 10
	raw, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	var fields map[string]json.RawMessage
	var executable *string
	if err != nil || len(raw) > max || jsoninput.Decode(raw, &fields, max) != nil || len(fields) != 1 ||
		fields["executable"] == nil || json.Unmarshal(fields["executable"], &executable) != nil || executable == nil {
		problem(w, http.StatusBadRequest, "invalid_input", "必须明确提供 CLI 路径或清空路径")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out, err := s.DSHCLI.RequestDSHCLIChange(ctx, *executable)
	if err != nil {
		var e *domain.Error
		if errors.As(err, &e) && e.Code == "invalid_input" {
			problem(w, http.StatusBadRequest, e.Code, e.Message)
			return
		}
		problem(w, http.StatusConflict, "conflict", "本机设置暂不可更改；请确认原任务及回执静止后刷新")
		return
	}
	respond(w, http.StatusOK, out)
}
