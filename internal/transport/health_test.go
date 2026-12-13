package transport

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// TestHealthRoutesContract pins the public health contract now that the
// handlers live in internal/transport/http: the transport router keeps the same
// paths, envelope, requestId and 503 behavior.
func TestHealthRoutesContract(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	call := func(path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", "http://localhost/api/v1"+path, nil)
		request.RemoteAddr = "127.0.0.1:1234"
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
	type envelope struct {
		Data      json.RawMessage `json:"data"`
		RequestID string          `json:"requestId"`
		Error     struct {
			Code    string          `json:"code"`
			Message string          `json:"message"`
			Details json.RawMessage `json:"details"`
		} `json:"error"`
	}
	parse := func(recorder *httptest.ResponseRecorder) envelope {
		t.Helper()
		var parsed envelope
		if err := json.Unmarshal(recorder.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("non-JSON response %d: %s", recorder.Code, recorder.Body.String())
		}
		return parsed
	}

	// Liveness is public, 200, and carries the standard success envelope.
	recorder := call("/health/live")
	if recorder.Code != http.StatusOK {
		t.Fatalf("live status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	live := parse(recorder)
	if live.RequestID == "" || !strings.Contains(string(live.Data), `"live"`) {
		t.Fatalf("live envelope = %s", recorder.Body.String())
	}

	// Readiness reports the database as reachable.
	recorder = call("/health/ready")
	if recorder.Code != http.StatusOK {
		t.Fatalf("ready status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	ready := parse(recorder)
	if ready.RequestID == "" || !strings.Contains(string(ready.Data), "degraded") {
		t.Fatalf("ready envelope = %s", recorder.Body.String())
	}

	// An unreachable database preserves the 503 UNAVAILABLE error envelope.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	recorder = call("/health/ready")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable ready status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	unavailable := parse(recorder)
	if unavailable.RequestID == "" {
		t.Fatalf("503 must carry requestId: %s", recorder.Body.String())
	}
	if unavailable.Error.Code != "UNAVAILABLE" || unavailable.Error.Message != "数据库不可用" {
		t.Fatalf("503 error = %s", recorder.Body.String())
	}
	if string(unavailable.Error.Details) != "[]" {
		t.Fatalf("503 details = %s, want []", unavailable.Error.Details)
	}
	if len(unavailable.Data) != 0 {
		t.Fatalf("503 must not carry data: %s", recorder.Body.String())
	}
}
