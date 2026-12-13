package transport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type stubPinger struct{ err error }

func (p stubPinger) Ping() error { return p.err }

func newHealthRouter(p Pinger, checks ...Check) *gin.Engine {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("requestId", "req-health")
		c.Next()
	})
	router.GET("/health/live", Live)
	router.GET("/health/ready", Ready(p, checks...))
	return router
}

func serve(t *testing.T, p Pinger, path string, checks ...Check) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.RemoteAddr = "127.0.0.1:1234"
	newHealthRouter(p, checks...).ServeHTTP(recorder, request)
	return recorder
}

func decodeReady(t *testing.T, recorder *httptest.ResponseRecorder) struct {
	Data struct {
		Status    string                     `json:"status"`
		CheckedAt int64                      `json:"checkedAt"`
		Checks    map[string]json.RawMessage `json:"checks"`
	} `json:"data"`
	RequestID string `json:"requestId"`
} {
	t.Helper()
	var parsed struct {
		Data struct {
			Status    string                     `json:"status"`
			CheckedAt int64                      `json:"checkedAt"`
			Checks    map[string]json.RawMessage `json:"checks"`
		} `json:"data"`
		RequestID string `json:"requestId"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("decode readiness body %s: %v", recorder.Body.String(), err)
	}
	return parsed
}

func TestLive(t *testing.T) {
	recorder := serve(t, stubPinger{}, "/health/live")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if got, want := recorder.Header().Get("Content-Type"), "application/json; charset=utf-8"; got != want {
		t.Fatalf("Content-Type = %q, want %q", got, want)
	}
	if got, want := recorder.Body.String(), `{"data":{"status":"live"},"requestId":"req-health"}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
}

func TestReadyHealthy(t *testing.T) {
	recorder := serve(t, stubPinger{}, "/health/ready")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	parsed := decodeReady(t, recorder)
	if parsed.RequestID != "req-health" || parsed.Data.Status != "ready" || parsed.Data.CheckedAt <= 0 {
		t.Fatalf("readiness payload = %s", recorder.Body.String())
	}
	if len(parsed.Data.Checks) != 0 {
		t.Fatalf("readiness without checks must not invent dependencies: %s", recorder.Body.String())
	}
}

func TestReadyOptionalDependencies(t *testing.T) {
	okCheck := Check{Name: "collector", Status: func(context.Context) (string, string) { return "ok", "" }}
	optional := Check{Name: "historian", Status: func(context.Context) (string, string) { return "not-configured", "" }}
	parsed := decodeReady(t, serve(t, stubPinger{}, "/health/ready", okCheck, optional))
	if parsed.Data.Status != "ready" {
		t.Fatalf("all healthy dependencies must report ready: %+v", parsed.Data)
	}

	degraded := Check{Name: "historian", Status: func(context.Context) (string, string) { return "unavailable", "历史数据库不可达" }}
	recorder := serve(t, stubPinger{}, "/health/ready", okCheck, degraded)
	if recorder.Code != http.StatusOK {
		t.Fatalf("optional dependency failure must keep readiness 200, got %d", recorder.Code)
	}
	parsed = decodeReady(t, recorder)
	if parsed.Data.Status != "degraded" {
		t.Fatalf("unavailable optional dependency must degrade readiness: %+v", parsed.Data)
	}
	if detail := string(parsed.Data.Checks["historian"]); detail == "" {
		t.Fatalf("degraded dependency detail missing: %+v", parsed.Data.Checks)
	}

	unknown := Check{Name: "collector", Status: func(ctx context.Context) (string, string) {
		if ctx.Err() != nil {
			t.Fatalf("check context must be alive")
		}
		return "unknown", ""
	}}
	parsed = decodeReady(t, serve(t, stubPinger{}, "/health/ready", unknown))
	if parsed.Data.Status != "degraded" {
		t.Fatalf("unknown dependency must degrade readiness: %+v", parsed.Data)
	}
}

func TestReadyUnavailable(t *testing.T) {
	recorder := serve(t, stubPinger{err: errors.New("db down")}, "/health/ready")

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
	if got, want := recorder.Body.String(), `{"error":{"code":"UNAVAILABLE","details":[],"message":"数据库不可用"},"requestId":"req-health"}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := envelope["data"]; ok {
		t.Fatalf("failure must not carry data: %s", recorder.Body.String())
	}
}
