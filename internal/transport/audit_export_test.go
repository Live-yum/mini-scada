package transport

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/audit"
)

func TestAuditExportAuthorizationRedactionAndLimit(t *testing.T) {
	db := auditFixture(t)
	_, err := db.Exec(`WITH RECURSIVE seq(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM seq WHERE x<10001) INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome,details_json) SELECT x,'point_batch','point','','success','{}' FROM seq`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome,details_json) VALUES(-4,'=secret','secret','secret','secret','{"password":"secret"}')`)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	handler := s.routes()
	call := func(path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "http://localhost/api/v1"+path, bytes.NewReader(data))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	credentials := map[string]string{"username": "admin", "password": "test-only-password-1974"}
	if w := call("/auth/setup", credentials, nil, ""); w.Code != 200 {
		t.Fatalf("setup: %d", w.Code)
	}
	login := call("/auth/login", credentials, nil, "")
	if login.Code != 200 {
		t.Fatalf("login: %d", login.Code)
	}
	var session struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if err = json.Unmarshal(login.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	cookie := login.Result().Cookies()[0]
	if w := call("/audit/export", nil, nil, ""); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := call("/audit/export", nil, cookie, ""); w.Code != 403 {
		t.Fatalf("csrf: %d", w.Code)
	}
	w := call("/audit/export", nil, cookie, session.Data.CSRF)
	if w.Code != 200 || w.Header().Get("X-Audit-Truncated") != "true" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("export: %d %v", w.Code, w.Header())
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff")))
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != auditRows+1 || rows[1][1] != "'-4" || rows[1][2] != "other" || rows[1][3] != "other" || rows[1][4] != "" || rows[1][5] != "unknown" {
		t.Fatalf("rows %d, first=%v", len(rows), rows[1])
	}
	var exportEvents int
	if err = db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='audit_export' AND object_type='admin' AND outcome='success'`).Scan(&exportEvents); err != nil || exportEvents != 1 {
		t.Fatalf("export event: %d %v", exportEvents, err)
	}
	auditExportSlot <- struct{}{}
	w = call("/audit/export", nil, cookie, session.Data.CSRF)
	<-auditExportSlot
	if w.Code != 429 {
		t.Fatalf("concurrency: %d", w.Code)
	}
}

func TestAuditExportSizeBound(t *testing.T) {
	var b audit.Buffer
	if _, err := b.Write(make([]byte, audit.MaxExportBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte{1}); err != audit.ErrExportSize {
		t.Fatalf("overflow: %v", err)
	}
}
