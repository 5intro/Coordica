package selfupdate

import (
	"coordica/internal/domain"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

// HTTP is mounted only on the existing guarded local console. The Center
// additionally uses its Owner authentication wrapper. Runner access is
// subject to the same local trust boundary as its existing local actions.
func (m *Manager) HTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	send := func(code int, value any) { w.WriteHeader(code); _ = json.NewEncoder(w).Encode(value) }
	problem := func(code int, message string) {
		send(code, map[string]string{"code": "update_request_rejected", "message": message})
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/local/update" {
		send(http.StatusOK, m.Status())
		return
	}
	if r.Method != http.MethodPost || (r.URL.Path != "/api/v1/local/update/check" && r.URL.Path != "/api/v1/local/update/stage" && r.URL.Path != "/api/v1/local/update/install") {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("X-Coordica-Local") != "1" {
		problem(http.StatusForbidden, "更新仅限本机工作台操作。")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		problem(http.StatusUnsupportedMediaType, "更新操作需要 JSON。")
		return
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	if err != nil || len(raw) > 4096 {
		problem(http.StatusBadRequest, "更新请求无效。")
		return
	}
	var input struct {
		OfferID string `json:"offer_id,omitempty"`
	}
	if strict(raw, &input) != nil {
		problem(http.StatusBadRequest, "更新请求无效。")
		return
	}
	if r.URL.Path == "/api/v1/local/update/check" {
		if input.OfferID != "" {
			problem(http.StatusBadRequest, "检查更新不接受版本参数。")
			return
		}
		send(http.StatusOK, m.Refresh())
		return
	}
	var status Status
	if r.URL.Path == "/api/v1/local/update/install" {
		status, err = m.RetryActivation(input.OfferID)
	} else {
		status, err = m.StartStage(input.OfferID)
	}
	if err != nil {
		var blocked *domain.UpdateBlocked
		if errors.As(err, &blocked) {
			send(http.StatusConflict, struct {
				Code      string                 `json:"code"`
				Message   string                 `json:"message"`
				Readiness domain.UpdateReadiness `json:"readiness"`
			}{"readiness_blocked", blocked.Error(), blocked.Readiness})
			return
		}
		problem(http.StatusConflict, "更新候选已变化或不可下载，请刷新状态。")
		return
	}
	send(http.StatusAccepted, status)
}
