package transport

// B13 回归：配置写接口在事务提交后应用采集器失败时，保留 500/COLLECTOR_ERROR
// 与既有文案，并在 error.details 标明 {field:"collector",reason:"sync_failed"}；
// 同时验证新增的“只重应用、不重写配置”端点 POST /api/v1/system/collector/resync
//（同源 + CSRF + 审计）。测试复用 d02_sensitive_headers_test.go 的 newHeaderHarness：
// 真实路由 + 会话/CSRF 中间件 + 真实 collector.Manager，故障注入用 DROP TABLE
// 让 collector.Sync 的配置读取失败（与 readiness/overview 既有测试同手法）。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

const b13ResyncPath = "/api/v1/system/collector/resync"

// b13Envelope 是最小的响应信封解码结构（只取本组断言需要的字段）。
type b13Envelope struct {
	Data      json.RawMessage `json:"data"`
	RequestID string          `json:"requestId"`
	Error     struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Field  string `json:"field"`
			Reason string `json:"reason"`
		} `json:"details"`
	} `json:"error"`
}

func b13Parse(t *testing.T, w *httptest.ResponseRecorder) b13Envelope {
	t.Helper()
	var env b13Envelope
	if e := json.Unmarshal(w.Body.Bytes(), &env); e != nil {
		t.Fatalf("响应不是合法 JSON（%d）：%s", w.Code, w.Body.String())
	}
	return env
}

// b13Request 精确控制会话 Cookie、CSRF 头与 Origin，用于验证鉴权/同源边界；
// origin 为空表示不带 Origin 头（既有 sameOrigin 语义视为同源）。
func b13Request(t *testing.T, h *headerHarness, method, path string, body any, withSession, withCSRF bool, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var e error
		if raw, e = json.Marshal(body); e != nil {
			t.Fatalf("编码请求体失败：%v", e)
		}
	}
	req := httptest.NewRequest(method, h.base+path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if withSession {
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	}
	if withCSRF {
		req.Header.Set("X-CSRF-Token", "csrf")
	}
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	return w
}

// b13AssertCollectorFailure 断言“配置已保存但采集器应用失败”的错误形态：
// 500 + code COLLECTOR_ERROR + 原文案 + details 仅一条 collector/sync_failed。
func b13AssertCollectorFailure(t *testing.T, w *httptest.ResponseRecorder, wantMessage string) b13Envelope {
	t.Helper()
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("状态码 = %d，期望 500：%s", w.Code, w.Body.String())
	}
	env := b13Parse(t, w)
	if env.Error.Code != "COLLECTOR_ERROR" {
		t.Fatalf("code = %q，期望 COLLECTOR_ERROR：%s", env.Error.Code, w.Body.String())
	}
	if env.Error.Message != wantMessage {
		t.Fatalf("message = %q，期望原文 %q", env.Error.Message, wantMessage)
	}
	if len(env.Error.Details) != 1 || env.Error.Details[0].Field != "collector" || env.Error.Details[0].Reason != "sync_failed" {
		t.Fatalf("details = %+v，期望 [{collector sync_failed}]：%s", env.Error.Details, w.Body.String())
	}
	return env
}

// b13CreateSimulatorConnection 用既有写接口保存一条 simulator 连接（创建接口本身
// 不触发 collector.Sync），返回连接 ID。
func b13CreateSimulatorConnection(t *testing.T, h *headerHarness, name string) string {
	t.Helper()
	res := h.do("POST", "/api/v1/connections", map[string]any{"name": name, "protocol": "simulator"})
	if res.Code != http.StatusOK {
		t.Fatalf("创建连接失败：%d %s", res.Code, res.Body)
	}
	var created struct {
		ID string `json:"id"`
	}
	h.data(res, &created)
	if created.ID == "" {
		t.Fatalf("创建连接未返回 id：%s", res.Body)
	}
	return created.ID
}

// TestCollectorResyncAppliesSavedConfig：成功路径返回 200 + applied=true；连续两次
// 重应用不写配置、不改 version/updated_ms；成功操作以 collector_resync 记入审计。
func TestCollectorResyncAppliesSavedConfig(t *testing.T) {
	h := newHeaderHarness(t)
	connID := b13CreateSimulatorConnection(t, h, "b13 resync")

	var version, updated int64
	if e := h.db.QueryRow("SELECT version,updated_ms FROM connections WHERE id=?", connID).Scan(&version, &updated); e != nil {
		t.Fatalf("读取配置基线失败：%v", e)
	}
	for i := 1; i <= 2; i++ {
		w := b13Request(t, h, "POST", b13ResyncPath, nil, true, true, h.base)
		if w.Code != http.StatusOK {
			t.Fatalf("第 %d 次重应用期望 200，得到 %d：%s", i, w.Code, w.Body)
		}
		env := b13Parse(t, w)
		var data struct {
			Applied bool `json:"applied"`
		}
		if e := json.Unmarshal(env.Data, &data); e != nil || !data.Applied {
			t.Fatalf("第 %d 次重应用 data = %s（err=%v），期望 {\"applied\":true}", i, env.Data, e)
		}
		if env.RequestID == "" {
			t.Fatalf("成功响应缺少 requestId：%s", w.Body)
		}
	}
	var versionAfter, updatedAfter int64
	if e := h.db.QueryRow("SELECT version,updated_ms FROM connections WHERE id=?", connID).Scan(&versionAfter, &updatedAfter); e != nil {
		t.Fatalf("读取配置失败：%v", e)
	}
	if versionAfter != version || updatedAfter != updated {
		t.Fatalf("重应用不应改写配置：version %d→%d，updated_ms %d→%d", version, versionAfter, updated, updatedAfter)
	}
	var action, objectType, outcome string
	if e := h.db.QueryRow("SELECT action,object_type,outcome FROM audit_logs WHERE action='collector_resync' ORDER BY id DESC LIMIT 1").Scan(&action, &objectType, &outcome); e != nil {
		t.Fatalf("未找到 collector_resync 审计记录：%v", e)
	}
	if objectType != "collector" || outcome != "success" {
		t.Fatalf("审计记录 = %s/%s/%s，期望 collector_resync/collector/success", action, objectType, outcome)
	}
}

// TestCollectorResyncReportsSyncFailureAndRecovers：采集器同步失败时返回 500 +
// collector/sync_failed 并记 failed 审计；故障恢复后同一端点重试成功（只重应用）。
func TestCollectorResyncReportsSyncFailureAndRecovers(t *testing.T) {
	h := newHeaderHarness(t)
	// 基线：空配置可成功应用，证明后续失败来自故障注入。
	if w := b13Request(t, h, "POST", b13ResyncPath, nil, true, true, h.base); w.Code != http.StatusOK {
		t.Fatalf("基线重应用期望 200，得到 %d：%s", w.Code, w.Body)
	}
	// 故障注入：connections 表不可读 → collector.Sync 读取配置失败。
	var ddl string
	if e := h.db.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name='connections'").Scan(&ddl); e != nil {
		t.Fatalf("读取 connections 建表语句失败：%v", e)
	}
	if _, e := h.db.Exec("DROP TABLE connections"); e != nil {
		t.Fatalf("故障注入失败：%v", e)
	}
	w := b13Request(t, h, "POST", b13ResyncPath, nil, true, true, h.base)
	b13AssertCollectorFailure(t, w, "采集器同步失败")
	var outcome string
	if e := h.db.QueryRow("SELECT outcome FROM audit_logs WHERE action='collector_resync' ORDER BY id DESC LIMIT 1").Scan(&outcome); e != nil {
		t.Fatalf("未找到失败重应用的审计记录：%v", e)
	}
	if outcome != "failed" {
		t.Fatalf("失败审计 outcome = %q，期望 failed", outcome)
	}
	// 恢复故障后，同一端点只重应用即成功（不重写配置、不产生版本冲突）。
	if _, e := h.db.Exec(ddl); e != nil {
		t.Fatalf("恢复 connections 表失败：%v", e)
	}
	recovered := b13Request(t, h, "POST", b13ResyncPath, nil, true, true, h.base)
	if recovered.Code != http.StatusOK {
		t.Fatalf("故障恢复后重应用期望 200，得到 %d：%s", recovered.Code, recovered.Body)
	}
}

// TestCollectorResyncRequiresSessionAndCSRF：未登录 401；缺 CSRF/跨源 403；
// 同源 + 正确 CSRF（含不带 Origin 头的既有同源语义）才放行。
func TestCollectorResyncRequiresSessionAndCSRF(t *testing.T) {
	h := newHeaderHarness(t)
	cases := []struct {
		name        string
		withSession bool
		withCSRF    bool
		origin      string
		wantStatus  int
		wantCode    string
	}{
		{name: "未登录", withSession: false, withCSRF: true, origin: h.base, wantStatus: http.StatusUnauthorized, wantCode: "UNAUTHORIZED"},
		{name: "缺少 CSRF", withSession: true, withCSRF: false, origin: h.base, wantStatus: http.StatusForbidden, wantCode: "CSRF_ERROR"},
		{name: "跨源", withSession: true, withCSRF: true, origin: "http://evil.example", wantStatus: http.StatusForbidden, wantCode: "CSRF_ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := b13Request(t, h, "POST", b13ResyncPath, nil, tc.withSession, tc.withCSRF, tc.origin)
			if w.Code != tc.wantStatus {
				t.Fatalf("状态码 = %d，期望 %d：%s", w.Code, tc.wantStatus, w.Body)
			}
			if env := b13Parse(t, w); env.Error.Code != tc.wantCode {
				t.Fatalf("code = %q，期望 %q：%s", env.Error.Code, tc.wantCode, w.Body)
			}
		})
	}
	// 不带 Origin 头的同源请求（既有 sameOrigin 语义）可正常应用。
	if w := b13Request(t, h, "POST", b13ResyncPath, nil, true, true, ""); w.Code != http.StatusOK {
		t.Fatalf("同源但无 Origin 头期望 200，得到 %d：%s", w.Code, w.Body)
	}
}

// TestCollectorSyncFailureCarriesCollectorDetailsOnSave：复用既有保存接口（启动连接）
// 验证 9 处 COLLECTOR_ERROR 的统一 details 形态：事务已提交但同步失败 → 500，
// 配置保留（enabled 已写入），details 含 collector/sync_failed。
func TestCollectorSyncFailureCarriesCollectorDetailsOnSave(t *testing.T) {
	h := newHeaderHarness(t)
	connID := b13CreateSimulatorConnection(t, h, "b13 save")
	// 故障注入：points 表不可读，使提交后的 collector.Sync 读取配置失败。
	if _, e := h.db.Exec("DROP TABLE points"); e != nil {
		t.Fatalf("故障注入失败：%v", e)
	}
	w := h.do("POST", "/api/v1/connections/"+connID+"/start", map[string]any{})
	b13AssertCollectorFailure(t, w, "连接状态已更新，但采集器同步失败")
	var enabled int
	if e := h.db.QueryRow("SELECT enabled FROM connections WHERE id=?", connID).Scan(&enabled); e != nil {
		t.Fatalf("读取连接失败：%v", e)
	}
	if enabled != 1 {
		t.Fatalf("返回 500 时配置应已保存：enabled=%d，期望 1", enabled)
	}
	// 同一路径的重试提示：resync 端点此时也应以同一 details 形态失败，便于前端统一处理。
	resync := b13Request(t, h, "POST", b13ResyncPath, nil, true, true, h.base)
	b13AssertCollectorFailure(t, resync, "采集器同步失败")
}

// TestCollectorResyncUnavailableWithoutCollector：嵌入式/未启动采集器模式下没有可
// 重应用的对象，返回 503 UNAVAILABLE，而不是伪造 applied=true。
func TestCollectorResyncUnavailableWithoutCollector(t *testing.T) {
	h := newHeaderHarness(t)
	h.s.collector = nil
	w := b13Request(t, h, "POST", b13ResyncPath, nil, true, true, h.base)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("状态码 = %d，期望 503：%s", w.Code, w.Body)
	}
	env := b13Parse(t, w)
	if env.Error.Code != "UNAVAILABLE" || env.Error.Message != "采集器不可用" {
		t.Fatalf("错误 = %q/%q，期望 UNAVAILABLE/采集器不可用", env.Error.Code, env.Error.Message)
	}
}
