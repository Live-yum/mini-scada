package transport

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// auditTestDB opens a private in-memory database migrated with the real schema.
func auditTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// auditRouter wires one audit handler with the requestId middleware the
// transport composition root installs, so envelope assertions match production bytes.
func auditRouter(method, path string, handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("requestId", "req-123")
		c.Next()
	})
	r.Handle(method, path, handler)
	return r
}

func TestAuditListValidation(t *testing.T) {
	db := auditTestDB(t)
	db.Close()
	r := auditRouter(http.MethodGet, "/audit", AuditList(db))
	cases := map[string]string{
		"/audit?limit=101":     "limit 须为 1 至 100",
		"/audit?limit=0":       "limit 须为 1 至 100",
		"/audit?limit=abc":     "limit 须为 1 至 100",
		"/audit?before=-1":     "before 无效",
		"/audit?before=secret": "before 无效",
	}
	for path, message := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d %s", path, w.Code, w.Body)
		}
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode: %v", path, err)
		}
		if body.Error.Code != "VALIDATION_ERROR" || body.Error.Message != message {
			t.Fatalf("%s: %+v", path, body.Error)
		}
	}
}

func TestAuditListWireShape(t *testing.T) {
	db := auditTestDB(t)
	if _, err := db.Exec(`INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome) VALUES
	 (1,'point_batch','point','','success'),
	 (2,'secret','secret','secret','secret'),
	 (3,'password_change','admin','0123456789abcdef0123456789abcdef','failed'),
	 (4,'=cmd','x','short','bogus'),
	 (5,'point_batch','point','','success')`); err != nil {
		t.Fatal(err)
	}
	r := auditRouter(http.MethodGet, "/audit", AuditList(db))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/audit?limit=2", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := `{"data":{"items":[{"action":"point_batch","id":"5","objectId":"","objectType":"point","outcome":"success","timeMs":5},{"action":"other","id":"4","objectId":"","objectType":"other","outcome":"unknown","timeMs":4}],"nextBefore":"4"},"requestId":"req-123"}`
	if got := w.Body.String(); got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	// A page without older rows reports a null cursor.
	r2 := auditRouter(http.MethodGet, "/audit", AuditList(db))
	w = httptest.NewRecorder()
	r2.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/audit?limit=100", nil))
	if got := w.Body.String(); !strings.Contains(got, `"nextBefore":null`) || !strings.Contains(got, `"id":"1"`) {
		t.Fatalf("last page: %s", got)
	}
}

func TestAuditListDatabaseError(t *testing.T) {
	db := auditTestDB(t)
	db.Close()
	r := auditRouter(http.MethodGet, "/audit", AuditList(db))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/audit", nil))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), `读取审计记录失败`) {
		t.Fatalf("error: %d %s", w.Code, w.Body)
	}
}

func TestAuditExportBusy(t *testing.T) {
	db := auditTestDB(t)
	gate := make(chan struct{}, 1)
	gate <- struct{}{}
	r := auditRouter(http.MethodPost, "/audit/export", AuditExport(db, gate))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/audit/export", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `EXPORT_BUSY`) {
		t.Fatalf("body: %s", w.Body)
	}
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	<-gate
}

func TestAuditExportSuccess(t *testing.T) {
	db := auditTestDB(t)
	if _, err := db.Exec(`INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome) VALUES
	 (7,'point_batch','point','0123456789abcdef0123456789abcdef','success'),
	 (-4,'=secret','secret','secret','secret')`); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{}, 1)
	r := auditRouter(http.MethodPost, "/audit/export", AuditExport(db, gate))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/audit/export", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := "\ufeffid,time_ms,action,object_type,object_id,outcome\n" +
		"2,'-4,other,other,,unknown\n" +
		"1,7,point_batch,point,0123456789abcdef0123456789abcdef,success\n"
	if got := w.Body.String(); got != want {
		t.Fatalf("csv = %q, want %q", got, want)
	}
	if got := w.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="audit.csv"` {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if got := w.Header().Get("X-Audit-Truncated"); got != "false" {
		t.Fatalf("X-Audit-Truncated = %q", got)
	}
	if len(gate) != 0 {
		t.Fatal("export gate was not released")
	}
}

func TestAuditExportDatabaseError(t *testing.T) {
	db := auditTestDB(t)
	db.Close()
	gate := make(chan struct{}, 1)
	r := auditRouter(http.MethodPost, "/audit/export", AuditExport(db, gate))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/audit/export", nil))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), `读取操作记录失败`) {
		t.Fatalf("error: %d %s", w.Code, w.Body)
	}
	if len(gate) != 0 {
		t.Fatal("export gate was not released")
	}
}
