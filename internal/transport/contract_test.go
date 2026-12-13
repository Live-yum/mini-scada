package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// TestAPIContractMatrix exercises the A2 acceptance cases against a real
// router: success envelope, invalid field details, unauthenticated, CSRF,
// pagination, 404, 409, 413, 429, 503, and leak checks.
func TestAPIContractMatrix(t *testing.T) {
	db, e := sql.Open("sqlite", "file:contract-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO admin(id,username,password_hash,updated_ms) VALUES(1,'root',?,?)`, password("a long test password"), now()); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('conn','Original','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	call := func(method, path string, body any, auth bool) *httptest.ResponseRecorder {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
			req.Header.Set("X-CSRF-Token", "csrf")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	type envelope struct {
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
	parse := func(w *httptest.ResponseRecorder) envelope {
		var x envelope
		if e := json.Unmarshal(w.Body.Bytes(), &x); e != nil {
			t.Fatalf("non-JSON response %d: %s", w.Code, w.Body.String())
		}
		return x
	}
	assertNoLeak := func(w *httptest.ResponseRecorder) {
		body := w.Body.String()
		for _, secret := range []string{"a long test password", "goroutine", "runtime.panic", ".go:"} {
			if strings.Contains(body, secret) {
				t.Fatalf("response leaks %q: %s", secret, body)
			}
		}
	}

	// success envelope
	w := call("GET", "/health/live", nil, false)
	if w.Code != 200 {
		t.Fatalf("health %d", w.Code)
	}
	x := parse(w)
	if x.RequestID == "" || !strings.Contains(string(x.Data), "live") {
		t.Fatalf("envelope: %s", w.Body.String())
	}

	// invalid field with details
	w = call("POST", "/auth/setup", map[string]string{"username": "root", "password": "short"}, false)
	if w.Code != 400 {
		t.Fatalf("setup short password %d", w.Code)
	}
	x = parse(w)
	if x.Error.Code != "VALIDATION_ERROR" || len(x.Error.Details) != 1 || x.Error.Details[0].Field != "password" {
		t.Fatalf("details: %s", w.Body.String())
	}
	assertNoLeak(w)

	// invalid pagination carries field details
	if _, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("token"), hash("csrf"), now(), now()+60000); e != nil {
		t.Fatal(e)
	}
	w = call("GET", "/connections?pageSize=201", nil, true)
	if w.Code != 400 {
		t.Fatalf("pageSize %d", w.Code)
	}
	x = parse(w)
	if len(x.Error.Details) != 1 || x.Error.Details[0].Field != "pageSize" {
		t.Fatalf("pageSize details: %s", w.Body.String())
	}

	// unauthenticated
	w = call("GET", "/connections", nil, false)
	if w.Code != 401 || parse(w).Error.Code != "UNAUTHORIZED" {
		t.Fatalf("unauth %d %s", w.Code, w.Body.String())
	}

	// wrong CSRF is rejected
	req := httptest.NewRequest("POST", "http://localhost/api/v1/connections", strings.NewReader(`{"name":"x","protocol":"simulator"}`))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != 403 || parse(w).Error.Code != "CSRF_ERROR" {
		t.Fatalf("csrf %d %s", w.Code, w.Body.String())
	}

	// pagination success shape
	w = call("GET", "/connections?page=1&pageSize=2", nil, true)
	if w.Code != 200 {
		t.Fatalf("list %d", w.Code)
	}
	var list struct {
		Data struct {
			Items    []json.RawMessage `json:"items"`
			Total    int               `json:"total"`
			Page     int               `json:"page"`
			PageSize int               `json:"pageSize"`
		} `json:"data"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &list); e != nil || list.Data.Page != 1 || list.Data.PageSize != 2 || list.Data.Total < 1 {
		t.Fatalf("list shape: %s", w.Body.String())
	}

	// 404 for missing resource
	w = call("GET", "/connections/0123456789abcdef0123456789abcdef", nil, true)
	if w.Code != 404 {
		t.Fatalf("404 %d %s", w.Code, w.Body.String())
	}

	// 409 for version conflict
	w = call("PATCH", "/connections/conn", map[string]any{"expectedVersion": 99, "name": "Stale"}, true)
	if w.Code != 409 {
		t.Fatalf("409 %d %s", w.Code, w.Body.String())
	}

	// 413 for oversized body
	big := bytes.Repeat([]byte("x"), 8<<20+1)
	req = httptest.NewRequest("POST", "http://localhost/api/v1/auth/login", bytes.NewReader(big))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != 413 || parse(w).Error.Code != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("413 %d %s", w.Code, w.Body.String())
	}

	// 429 after repeated failed logins (5/min per IP and account)
	for i := 0; i < 5; i++ {
		call("POST", "/auth/login", map[string]string{"username": "root", "password": "wrong password value"}, false)
	}
	w = call("POST", "/auth/login", map[string]string{"username": "root", "password": "wrong password value"}, false)
	if w.Code != 429 || parse(w).Error.Code != "RATE_LIMITED" {
		t.Fatalf("429 %d %s", w.Code, w.Body.String())
	}
	assertNoLeak(w)

	// 503 when the historian dependency is unavailable
	w = call("POST", "/values/history", map[string]any{"pointIds": []string{"0123456789abcdef0123456789abcdef"}, "start": "2026-12-08T00:00:00Z", "end": "2026-12-08T01:00:00Z", "limit": 100}, true)
	if w.Code != 503 {
		t.Fatalf("503 %d %s", w.Code, w.Body.String())
	}
	if code := parse(w).Error.Code; code != "HISTORIAN_UNAVAILABLE" {
		t.Fatalf("503 code %s", code)
	}
}
