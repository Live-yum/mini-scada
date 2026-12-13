package transport

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrendGroupsRequireAdminAndCSRF(t *testing.T) {
	h := newViewHarness(t)
	if response := h.do(http.MethodGet, "/api/v1/trend-groups", nil, false); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous read: %d %s", response.Code, response.Body)
	}
	if response := h.do(http.MethodPost, "/api/v1/trend-groups", map[string]any{"name": "测试"}, false); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous write: %d %s", response.Code, response.Body)
	}
	req := httptest.NewRequest(http.MethodPost, h.base+"/api/v1/trend-groups", bytes.NewBufferString(`{"name":"测试"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", h.base)
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: %d %s", w.Code, w.Body)
	}
}
