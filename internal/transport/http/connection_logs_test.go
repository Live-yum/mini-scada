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

// logsConnA and logsConnB are the 32-character hex connection IDs seeded by
// connectionLogsTestDB.
const (
	logsConnA = "0123456789abcdef0123456789abcdef"
	logsConnB = "ffffffffffffffffffffffffffffffff"
)

// connectionLogsTestDB opens a private in-memory database migrated with the real
// schema and seeds two connections for the event rows.
func connectionLogsTestDB(t *testing.T) *sql.DB {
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
	for _, seed := range []struct{ id, name string }{{logsConnA, "logs-a"}, {logsConnB, "logs-b"}} {
		if _, err = db.Exec("INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,'simulator','{}',0,0)", seed.id, seed.name); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// connectionLogsRouter wires the /logs handler with the requestId middleware
// the transport composition root installs, so envelope assertions match production bytes.
func connectionLogsRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("requestId", "req-123")
		c.Next()
	})
	r.GET("/logs", handler)
	return r
}

func serveConnectionLogs(r *gin.Engine, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func TestConnectionLogsValidation(t *testing.T) {
	db := connectionLogsTestDB(t)
	r := connectionLogsRouter(ConnectionLogs(db))
	cases := []struct {
		query, message, field, reason string
	}{
		{"?limit=0", "limit 须为 1 至 100", "limit", "invalid"},
		{"?limit=101", "limit 须为 1 至 100", "limit", "invalid"},
		{"?limit=abc", "limit 须为 1 至 100", "limit", "invalid"},
		{"?before=0", "before 无效", "before", "invalid"},
		{"?before=-1", "before 无效", "before", "invalid"},
		{"?before=abc", "before 无效", "before", "invalid"},
		{"?connectionId=zz", "connectionId 无效", "connectionId", "invalid"},
		{"?connectionId=", "connectionId 无效", "connectionId", "invalid"},
		{"?connectionId=0123456789ABCDEF0123456789abcdef", "connectionId 无效", "connectionId", "invalid"},
		{"?state=weird", "state 无效", "state", "invalid"},
		{"?state=", "state 无效", "state", "invalid"},
		{"?from=bad", "from 无效", "from", "invalid"},
		{"?to=bad", "to 无效", "to", "invalid"},
		{"?from=3000&to=2000", "时间范围无效", "to", "before_from"},
		{"?from=bad&to=bad", "from 无效", "from", "invalid"},
	}
	for _, tc := range cases {
		w := serveConnectionLogs(r, "/logs"+tc.query)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d %s", tc.query, w.Code, w.Body)
		}
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Details []struct {
					Field  string `json:"field"`
					Reason string `json:"reason"`
				} `json:"details"`
			} `json:"error"`
			RequestID string          `json:"requestId"`
			Data      json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode: %v", tc.query, err)
		}
		if body.Error.Code != "VALIDATION_ERROR" || body.Error.Message != tc.message {
			t.Fatalf("%s: %+v", tc.query, body.Error)
		}
		if len(body.Error.Details) != 1 || body.Error.Details[0].Field != tc.field || body.Error.Details[0].Reason != tc.reason {
			t.Fatalf("%s: details %+v", tc.query, body.Error.Details)
		}
		if body.RequestID != "req-123" {
			t.Fatalf("%s: requestId %q", tc.query, body.RequestID)
		}
		if len(body.Data) != 0 {
			t.Fatalf("%s: failure carried data: %s", tc.query, body.Data)
		}
	}
}

func TestConnectionLogsWireShape(t *testing.T) {
	db := connectionLogsTestDB(t)
	if _, err := db.Exec("INSERT INTO connection_events(id,connection_id,time_ms,state,reason) VALUES" +
		"(1,'" + logsConnA + "',1,'connecting','worker_started')," +
		"(2,'" + logsConnA + "',2,'connected','sample_ok')," +
		"(3,'" + logsConnB + "',3,'weird','password=secret')"); err != nil {
		t.Fatal(err)
	}
	r := connectionLogsRouter(ConnectionLogs(db))

	w := serveConnectionLogs(r, "/logs?limit=2")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := `{"data":{"items":[{"connectionId":"ffffffffffffffffffffffffffffffff","id":"3","reason":"other","state":"unknown","timeMs":3},{"connectionId":"0123456789abcdef0123456789abcdef","id":"2","reason":"sample_ok","state":"connected","timeMs":2}],"nextBefore":"2"},"requestId":"req-123"}`
	if got := w.Body.String(); got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	if got := w.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}

	w = serveConnectionLogs(r, "/logs?limit=1&before=2")
	want = `{"data":{"items":[{"connectionId":"0123456789abcdef0123456789abcdef","id":"1","reason":"worker_started","state":"connecting","timeMs":1}],"nextBefore":null},"requestId":"req-123"}`
	if got := w.Body.String(); got != want {
		t.Fatalf("cursor body = %s, want %s", got, want)
	}
}

func TestConnectionLogsEmptyPage(t *testing.T) {
	db := connectionLogsTestDB(t)
	r := connectionLogsRouter(ConnectionLogs(db))
	w := serveConnectionLogs(r, "/logs")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	want := `{"data":{"items":[],"nextBefore":null},"requestId":"req-123"}`
	if got := w.Body.String(); got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
}

func TestConnectionLogsFilters(t *testing.T) {
	db := connectionLogsTestDB(t)
	rows := []struct {
		id    int64
		conn  string
		state string
		ms    int64
	}{
		{1, logsConnA, "connecting", 1000},
		{2, logsConnA, "connected", 2000},
		{3, logsConnB, "connected", 3000},
		{4, logsConnB, "disconnected", 4000},
	}
	for _, row := range rows {
		if _, err := db.Exec("INSERT INTO connection_events(id,connection_id,time_ms,state,reason) VALUES(?,?,?,?,'sample_ok')", row.id, row.conn, row.ms, row.state); err != nil {
			t.Fatal(err)
		}
	}
	r := connectionLogsRouter(ConnectionLogs(db))
	type page struct {
		Data struct {
			Items []struct {
				ID           string `json:"id"`
				ConnectionID string `json:"connectionId"`
				State        string `json:"state"`
				TimeMs       int64  `json:"timeMs"`
			} `json:"items"`
			NextBefore *string `json:"nextBefore"`
		} `json:"data"`
	}
	list := func(target string) (page, string) {
		t.Helper()
		w := serveConnectionLogs(r, target)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", target, w.Code, w.Body)
		}
		var p page
		if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
			t.Fatalf("%s: decode: %v", target, err)
		}
		ids := make([]string, 0, len(p.Data.Items))
		for _, item := range p.Data.Items {
			ids = append(ids, item.ID)
		}
		return p, strings.Join(ids, ",")
	}
	checks := []struct{ target, want string }{
		{"/logs", "4,3,2,1"},
		{"/logs?connectionId=" + logsConnA, "2,1"},
		{"/logs?state=disconnected", "4"},
		{"/logs?from=2500&to=4500", "4,3"},
		{"/logs?from=2026-12-10T00:00:00Z", ""},
		{"/logs?to=3000", "2,1"},
		{"/logs?limit=100", "4,3,2,1"},
		{"/logs?before=1", ""},
	}
	for _, check := range checks {
		if _, ids := list(check.target); ids != check.want {
			t.Fatalf("%s: ids=%q want %q", check.target, ids, check.want)
		}
	}

	// A short page carries a cursor; the cursor page continues older rows.
	p, ids := list("/logs?limit=1")
	if ids != "4" || p.Data.NextBefore == nil || *p.Data.NextBefore != "4" {
		t.Fatalf("first cursor page: ids=%q next=%v", ids, p.Data.NextBefore)
	}
	if _, ids = list("/logs?limit=1&before=" + *p.Data.NextBefore); ids != "3" {
		t.Fatalf("cursor continuation: ids=%q", ids)
	}
	// The last page reports a null cursor.
	if p, _ = list("/logs?limit=100"); p.Data.NextBefore != nil {
		t.Fatalf("last page cursor: %v", *p.Data.NextBefore)
	}
	if p.Data.Items[0].ConnectionID != logsConnB || p.Data.Items[0].State != "disconnected" || p.Data.Items[0].TimeMs != 4000 {
		t.Fatalf("newest row: %+v", p.Data.Items[0])
	}
}

func TestConnectionLogsDatabaseError(t *testing.T) {
	db := connectionLogsTestDB(t)
	db.Close()
	r := connectionLogsRouter(ConnectionLogs(db))
	w := serveConnectionLogs(r, "/logs")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{`"code":"INTERNAL_ERROR"`, `"message":"读取连接日志失败"`, `"details":[]`, `"requestId":"req-123"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %s missing %s", body, want)
		}
	}
}
