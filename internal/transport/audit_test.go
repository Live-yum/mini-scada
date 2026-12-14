package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/transport/http"
	_ "modernc.org/sqlite"
)

func auditFixture(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestAuditWhitelistRedactionAndAuthorization(t *testing.T) {
	db := auditFixture(t)
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/v1/audit", nil))
	if w.Code != 401 {
		t.Fatalf("anonymous audit: %d %s", w.Code, w.Body)
	}
	r := gin.New()
	r.Use(s.auditActions)
	r.PATCH("/api/v1/connections/:id", func(c *gin.Context) { c.Status(500) })
	w = httptest.NewRecorder()
	req := httptest.NewRequest("PATCH", "/api/v1/connections/0123456789abcdef0123456789abcdef?password=secret", bytes.NewBufferString(`{"password":"secret"}`))
	r.ServeHTTP(w, req)
	var action, objectID, outcome, details string
	if err := db.QueryRow(`SELECT action,object_id,outcome,details_json FROM audit_logs`).Scan(&action, &objectID, &outcome, &details); err != nil {
		t.Fatal(err)
	}
	if action != "connection_edit" || objectID != "0123456789abcdef0123456789abcdef" || outcome != "failed" || details != "{}" {
		t.Fatalf("audit: %q %q %q %q", action, objectID, outcome, details)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("PATCH", "/api/v1/connections/secret", nil))
	if err := db.QueryRow(`SELECT object_id FROM audit_logs ORDER BY id DESC LIMIT 1`).Scan(&objectID); err != nil || objectID != "" {
		t.Fatalf("path leaked: %q %v", objectID, err)
	}
}

func TestImportMappingAuditOnlyContainsFixedMetadata(t *testing.T) {
	db := auditFixture(t)
	r := gin.New()
	r.Use((&server{db: db}).auditActions)
	r.POST("/api/v1/imports/:id/mappings", func(c *gin.Context) {
		if c.Query("fail") == "1" {
			c.Status(409)
			return
		}
		c.Status(200)
	})
	id := "0123456789abcdef0123456789abcdef"
	for _, q := range []string{"", "?fail=1&secret=private"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/imports/"+id+"/mappings"+q, strings.NewReader(`{"action":"confirm","pointId":"secret"}`)))
	}
	rows, err := db.Query(`SELECT action,object_type,object_id,outcome,details_json FROM audit_logs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for _, expected := range []string{"success", "failed"} {
		var action, typ, objectID, outcome, details string
		if !rows.Next() || rows.Scan(&action, &typ, &objectID, &outcome, &details) != nil || action != "screen_import_mapping" || typ != "import" || objectID != id || outcome != expected || details != "{}" {
			t.Fatalf("unsafe or missing audit: %q %q %q %q %q", action, typ, objectID, outcome, details)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("extra audit row: %v", rows.Err())
	}
}

func TestAuditPaginationAndRetention(t *testing.T) {
	db := auditFixture(t)
	_, err := db.Exec(`WITH RECURSIVE seq(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM seq WHERE x<10002) INSERT INTO audit_logs(time_ms,action,object_type,object_id,outcome,details_json) SELECT x,'password=secret','secret','secret','secret','{"password":"secret"}' FROM seq`)
	if err != nil {
		t.Fatal(err)
	}
	if err = saveAudit(context.Background(), db, auditAction{Action: "point_batch", ObjectType: "point"}, "", "success"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = db.QueryRow(`SELECT count(*) FROM audit_logs`).Scan(&n); err != nil || n != auditRows {
		t.Fatalf("retention: %d %v", n, err)
	}
	r := gin.New()
	r.GET("/audit", transport.AuditList(db))
	call := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := call("/audit?limit=2")
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("redaction: %d %s", w.Code, w.Body)
	}
	var result struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			Next string `json:"nextBefore"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Data.Items) != 2 || result.Data.Next != result.Data.Items[1].ID {
		t.Fatalf("first page: %s %v", w.Body, err)
	}
	w = call(fmt.Sprintf("/audit?limit=2&before=%s", result.Data.Next))
	if w.Code != 200 {
		t.Fatalf("second page: %d %s", w.Code, w.Body)
	}
	var second struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &second); err != nil || len(second.Data.Items) != 2 {
		t.Fatalf("cursor: %s %v", w.Body, err)
	}
	nextID, _ := strconv.ParseInt(result.Data.Next, 10, 64)
	secondID, _ := strconv.ParseInt(second.Data.Items[0].ID, 10, 64)
	if secondID >= nextID {
		t.Fatalf("cursor moved in wrong direction: %s", w.Body)
	}
	for _, path := range []string{"/audit?limit=101", "/audit?limit=0", "/audit?before=-1", "/audit?before=secret"} {
		if got := call(path).Code; got != 400 {
			t.Fatalf("%s: %d", path, got)
		}
	}
	_, err = db.Exec(`INSERT INTO audit_logs(id,time_ms,action,object_type,outcome) VALUES(9007199254740993,1,'point_batch','point','success')`)
	if err != nil {
		t.Fatal(err)
	}
	w = call("/audit?limit=1")
	if !strings.Contains(w.Body.String(), `"id":"9007199254740993"`) || !strings.Contains(w.Body.String(), `"nextBefore":"9007199254740993"`) {
		t.Fatalf("large cursor lost precision: %s", w.Body)
	}
}

// TestAuditVocabularyCoversStateChangingRoutes keeps the fixed audit vocabulary
// in sync with the real router. Every state-changing /api/v1 route must be
// audited unless it is deliberately read-only or session-lifecycle; every
// vocabulary entry must name a route that still exists, so a parameter rename
// cannot silently stop auditing.
func TestAuditVocabularyCoversStateChangingRoutes(t *testing.T) {
	db := auditFixture(t)
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	mutations := map[string]bool{"POST": true, "PUT": true, "PATCH": true, "DELETE": true}
	// Not audited on purpose: read-only queries/exports/previews, session
	// bootstrap/logout, and connectivity probes that persist no configuration.
	notAudited := map[string]bool{
		"POST /api/v1/auth/setup":                      true,
		"POST /api/v1/auth/login":                      true,
		"POST /api/v1/auth/logout":                     true,
		"POST /api/v1/settings/certificate/inspect":    true,
		"POST /api/v1/points/inspect":                  true, // metadata only, no configuration or sample writes
		"POST /api/v1/values/latest":                   true,
		"POST /api/v1/values/history":                  true,
		"POST /api/v1/values/history/export":           true,
		"POST /api/v1/screens/:id/export":              true,
		"POST /api/v1/imports/preview":                 true,
		"POST /api/v1/connection-imports/preview":      true,
		"POST /api/v1/connections/:id/browse":          true,
		"POST /api/v1/connections/:id/discover-cancel": true,
		"POST /api/v1/connections/:id/mqtt-preview":    true,
		"POST /api/v1/runtime/:slug/renew":             true, // viewer session renewal, no configuration changes
		"POST /api/v1/runtime/:slug/exchange":          true,
	}
	registered := map[string]bool{}
	for _, route := range router.Routes() {
		key := route.Method + " " + route.Path
		registered[key] = true
		if !strings.HasPrefix(route.Path, "/api/v1/") || !mutations[route.Method] || notAudited[key] {
			continue
		}
		if _, ok := auditActions[key]; !ok {
			t.Errorf("state-changing route %q has no audit vocabulary entry", key)
		}
	}
	// importer.RegisterCommit is documented in OpenAPI and exercised by importer
	// tests, but the transport router does not mount it yet. Keep its vocabulary entry so
	// wiring the handler later cannot silently drop auditing.
	declaredOnly := map[string]bool{"POST /api/v1/screens/:id/import-zip": true}
	for key := range auditActions {
		if declaredOnly[key] {
			continue
		}
		if !registered[key] {
			t.Errorf("audit vocabulary references unregistered route %q", key)
		}
	}
}

// The newly covered operations must be recorded under their fixed vocabulary and
// survive list redaction (an unknown pair would be replaced by other/other).
func TestAuditNewActionsAreRecordedAndSanitized(t *testing.T) {
	db := auditFixture(t)
	r := gin.New()
	r.Use((&server{db: db}).auditActions)
	id := "0123456789abcdef0123456789abcdef"
	keys := []string{
		"DELETE /api/v1/screens/:id",
		"POST /api/v1/screens/:id/duplicate",
		"POST /api/v1/screens/folders",
		"PATCH /api/v1/screens/folders/:id",
		"DELETE /api/v1/screens/folders/:id",
		"POST /api/v1/screens/:id/tokens",
		"DELETE /api/v1/screens/:id/tokens/:tokenId",
		"PATCH /api/v1/settings",
		"POST /api/v1/settings/test",
		"POST /api/v1/backups/:id/restore",
		"POST /api/v1/backups",
		"POST /api/v1/connections/:id/test",
		"POST /api/v1/connections/:id/restart",
		"POST /api/v1/connections/:id/duplicate",
		"POST /api/v1/imports",
		"POST /api/v1/imports/version",
		"POST /api/v1/imports/:id/mappings/batch",
		"POST /api/v1/imports/:id/commit/per-screen",
		"POST /api/v1/imports/:id/screens/:screen/cancel",
		"POST /api/v1/imports/:id/screens/:screen/retry",
		"DELETE /api/v1/import-tasks/:id",
		"POST /api/v1/screens/:id/import",
		"POST /api/v1/screens/import-batch",
		"POST /api/v1/connection-imports/commit",
		"POST /api/v1/point-imports/preview",
	}
	for _, key := range keys {
		method, path, ok := strings.Cut(key, " ")
		if !ok {
			t.Fatalf("bad vocabulary key %q", key)
		}
		// The middleware reads the matched route template, never the raw URL.
		concrete := strings.NewReplacer(":tokenId", id, ":screen", id, ":id", id).Replace(path)
		wantID := ""
		if strings.Contains(path, ":id") {
			wantID = id
		}
		r.Handle(method, path, func(c *gin.Context) { c.Status(200) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, concrete, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d", key, w.Code)
		}
		var action, objectType, objectID, outcome string
		if err := db.QueryRow(`SELECT action,object_type,object_id,outcome FROM audit_logs ORDER BY id DESC LIMIT 1`).Scan(&action, &objectType, &objectID, &outcome); err != nil {
			t.Fatalf("%s: audit row missing: %v", key, err)
		}
		if action == "other" || objectType == "other" || outcome != "success" || objectID != wantID {
			t.Fatalf("%s: audit %q %q %q %q", key, action, objectType, objectID, outcome)
		}
	}
}
