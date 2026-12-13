package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

// newTestContext returns a gin context bound to a recorder with a requestId
// already populated the way the transport composition root's middleware does.
func newTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	ctx.Set("requestId", "req-123")
	return ctx, recorder
}

func assertJSONHeader(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	if got, want := recorder.Header().Get("Content-Type"), "application/json; charset=utf-8"; got != want {
		t.Fatalf("Content-Type = %q, want %q", got, want)
	}
}

func TestOKEnvelope(t *testing.T) {
	ctx, recorder := newTestContext()
	OK(ctx, gin.H{"status": "live"})

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	assertJSONHeader(t, recorder)
	if got, want := recorder.Body.String(), `{"data":{"status":"live"},"requestId":"req-123"}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(envelope) != 2 {
		t.Fatalf("envelope keys = %v, want exactly data+requestId", envelope)
	}
	if _, ok := envelope["error"]; ok {
		t.Fatalf("success must not carry error: %s", recorder.Body.String())
	}
	if string(envelope["data"]) != `{"status":"live"}` {
		t.Fatalf("data = %s", envelope["data"])
	}
	if string(envelope["requestId"]) != `"req-123"` {
		t.Fatalf("requestId = %s", envelope["requestId"])
	}
}

// TestOKKeepsEmptyData guards the shape for empty payloads: "data" must be
// present as {} rather than dropped by omitempty.
func TestOKKeepsEmptyData(t *testing.T) {
	ctx, recorder := newTestContext()
	OK(ctx, gin.H{})

	if got, want := recorder.Body.String(), `{"data":{},"requestId":"req-123"}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
}

func TestFailEnvelope(t *testing.T) {
	ctx, recorder := newTestContext()
	Fail(ctx, http.StatusBadRequest, "VALIDATION_ERROR", "参数无效")

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
	assertJSONHeader(t, recorder)
	if got, want := recorder.Body.String(), `{"error":{"code":"VALIDATION_ERROR","details":[],"message":"参数无效"},"requestId":"req-123"}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	if !ctx.IsAborted() {
		t.Fatal("Fail must abort the handler chain")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := envelope["data"]; ok {
		t.Fatalf("failure must not carry data: %s", recorder.Body.String())
	}
	var payload struct {
		Error struct {
			Code    string          `json:"code"`
			Message string          `json:"message"`
			Details json.RawMessage `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.Error.Code != "VALIDATION_ERROR" || payload.Error.Message != "参数无效" {
		t.Fatalf("error = %+v", payload.Error)
	}
	if string(payload.Error.Details) != "[]" {
		t.Fatalf("details = %s, want [] (present, not null)", payload.Error.Details)
	}
}

func TestFailFieldsDetails(t *testing.T) {
	ctx, recorder := newTestContext()
	FailFields(ctx, http.StatusUnprocessableEntity, "VALIDATION_ERROR", "字段无效",
		[2]string{"name", "必填"}, [2]string{"pageSize", "最大 200"})

	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", recorder.Code)
	}
	assertJSONHeader(t, recorder)
	want := `{"error":{"code":"VALIDATION_ERROR","details":[{"field":"name","reason":"必填"},{"field":"pageSize","reason":"最大 200"}],"message":"字段无效"},"requestId":"req-123"}`
	if got := recorder.Body.String(); got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	if !ctx.IsAborted() {
		t.Fatal("FailFields must abort the handler chain")
	}
}

func TestFailFieldsEmptyDetails(t *testing.T) {
	ctx, recorder := newTestContext()
	FailFields(ctx, http.StatusBadRequest, "VALIDATION_ERROR", "字段无效")

	if got, want := recorder.Body.String(), `{"error":{"code":"VALIDATION_ERROR","details":[],"message":"字段无效"},"requestId":"req-123"}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
}

// TestRequestIDDefaultsToEmpty documents the fallback when the middleware did
// not populate the gin context: the key stays present with an empty value.
func TestRequestIDDefaultsToEmpty(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/", nil)

	OK(ctx, gin.H{"status": "live"})
	if got, want := recorder.Body.String(), `{"data":{"status":"live"},"requestId":""}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
}
