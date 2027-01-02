package localhttp

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"time"

	"coordica/internal/agent"
	"coordica/internal/jsoninput"
)

type FormalExecutionDiagnostic interface {
	FormalDiagnosticStatus() agent.FormalDiagnosticView
	RequestFormalDiagnostic(context.Context, string, string, string) (agent.FormalExecutionReport, error)
}

// Invoked only on the machine-local guarded console. Remote Center operators
// may inspect receipts, but cannot launch a model turn on another user's PC.
func FormalExecution(d FormalExecutionDiagnostic, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, code, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
	}
	if d == nil {
		fail(http.StatusNotFound, "unavailable", "本机正式诊断不可用")
		return
	}
	if r.URL.RawQuery != "" {
		fail(http.StatusBadRequest, "invalid_input", "诊断不接受 URL 参数")
		return
	}
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(d.FormalDiagnosticStatus())
		return
	}
	if r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "invalid_input", "未知诊断操作")
		return
	}
	if r.Header.Get("Origin") == "" && r.Header.Get("X-Coordica-Local") != "1" {
		fail(http.StatusForbidden, "forbidden", "请从本机诊断界面主动开始")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(http.StatusUnsupportedMediaType, "invalid_input", "诊断需要 JSON")
		return
	}
	defer r.Body.Close()
	const limit = 4096
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	var input struct {
		Role   string `json:"role"`
		Model  string `json:"model"`
		Effort string `json:"effort"`
	}
	if err != nil || len(raw) > limit || jsoninput.Decode(raw, &input, limit) != nil || (input.Role != "implement" && input.Role != "review") || len(input.Model) > 200 || len(input.Effort) > 50 {
		fail(http.StatusBadRequest, "invalid_input", "请选择开发或独立审查及已配置的模型")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if _, err = d.RequestFormalDiagnostic(ctx, input.Role, input.Model, input.Effort); err != nil {
		fail(http.StatusConflict, "conflict", "诊断尚未启动：请核对本机空闲、原模型和推理强度后再尝试")
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(d.FormalDiagnosticStatus())
}
