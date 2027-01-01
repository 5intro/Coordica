package networkconfig

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"coordica/internal/jsoninput"
)

// HTTP is registered only on the guarded loopback console. Center wraps it
// with Owner authentication; the Runner's own console grants local settings.
func (m *Manager) HTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, code, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
	}
	if r.URL.RawQuery != "" {
		fail(400, "invalid_input", "网络配置不接受 URL 参数")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if r.ContentLength != 0 {
			fail(400, "invalid_input", "网络配置状态不接受请求正文")
			return
		}
		_ = json.NewEncoder(w).Encode(m.Status())
	case http.MethodPost:
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" {
			fail(415, "invalid_input", "网络配置需要 JSON")
			return
		}
		if r.Header.Get("Origin") == "" && r.Header.Get("X-Coordica-Local") != "1" {
			fail(403, "forbidden", "仅可从本机工作台修改网络配置")
			return
		}
		defer r.Body.Close()
		const max = 32 << 10
		raw, err := io.ReadAll(io.LimitReader(r.Body, max+1))
		var input SaveRequest
		if err != nil || len(raw) > max || jsoninput.Decode(raw, &input, max) != nil {
			fail(400, "invalid_input", "无效网络配置（禁止在地址中嵌入凭据）")
			return
		}
		result, err := m.Save(input)
		if errors.Is(err, ErrRevision) {
			fail(409, "version_conflict", "配置已变化，请刷新后重试")
			return
		}
		if errors.Is(err, ErrProfile) {
			fail(400, "invalid_input", "代理模式或地址不正确；只接受非秘密 HTTP(S) 代理源")
			return
		}
		if err != nil {
			fail(500, "save_failed", "无法保存本机网络配置")
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	default:
		fail(405, "invalid_input", "不支持的请求")
	}
}

// ProbeHTTP is local and explicit; never tests a caller-selected URL, and
// reports active settings, not a pending saved configuration.
func (m *Manager) ProbeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, code, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
	}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		fail(400, "invalid_input", "只接受本机显式检测请求")
		return
	}
	if r.Header.Get("Origin") == "" && r.Header.Get("X-Coordica-Local") != "1" {
		fail(403, "forbidden", "仅可从本机工作台检测")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(415, "invalid_input", "检测请求需要 JSON")
		return
	}
	defer r.Body.Close()
	var in struct {
		Component Component `json:"component"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 2049))
	if err != nil || len(raw) > 2048 || jsoninput.Decode(raw, &in, 2048) != nil || (in.Component != Update && in.Component != Git && in.Component != Model && in.Component != Sandbox) {
		fail(400, "invalid_input", "未知网络组件")
		return
	}
	m.mu.Lock()
	if m.lastProbe == nil {
		m.lastProbe = map[Component]time.Time{}
	}
	now := time.Now()
	if now.Sub(m.lastProbe[in.Component]) < 15*time.Second {
		m.mu.Unlock()
		fail(409, "retry_later", "检测太频繁，请稍后重试")
		return
	}
	m.lastProbe[in.Component] = now
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	var result ProbeResult
	if in.Component == Sandbox && m.SandboxProbe != nil {
		result = m.SandboxProbe(ctx)
	} else {
		result = ProbeTransport(ctx, in.Component)
	}
	_ = json.NewEncoder(w).Encode(result)
}
