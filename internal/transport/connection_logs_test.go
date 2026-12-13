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
	"mini-scada/migrations"
	_ "modernc.org/sqlite"
)

func newLogsServer(t *testing.T) (*server, func(string, string) *httptest.ResponseRecorder) {
	t.Helper()
	db, e := sql.Open("sqlite", "file:logs-"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(strings.TrimPrefix(migrations.Initial, "\ufeff")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("token"), hash("csrf"), now(), now()+60000); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('0123456789abcdef0123456789abcdef','demo','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	get := func(path, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://localhost/api/v1"+path+query, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	return s, get
}

func TestConnectionStateRecorderSanitizesAndRotates(t *testing.T) {
	s, get := newLogsServer(t)
	rec := newConnectionStateRecorder(s.db)
	rec.RecordConnectionState("0123456789abcdef0123456789abcdef", "connecting", "worker_started")
	rec.RecordConnectionState("0123456789abcdef0123456789abcdef", "connected", "sample_ok")
	rec.RecordConnectionState("0123456789abcdef0123456789abcdef", "connected", "sample_ok") // duplicate: still stored
	deadline := time.Now().Add(2 * time.Second)
	for {
		var n int
		_ = s.db.QueryRow("SELECT count(*) FROM connection_events").Scan(&n)
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("events not recorded: %d", n)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Corrupted or foreign rows are rewritten to the fixed vocabulary.
	if _, e := s.db.Exec(`INSERT INTO connection_events(connection_id,time_ms,state,reason) VALUES('0123456789abcdef0123456789abcdef',?,'weird','password=secret')`, now()); e != nil {
		t.Fatal(e)
	}
	w := get("/logs", "")
	if w.Code != 200 {
		t.Fatalf("logs: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if strings.Contains(body, "secret") || strings.Contains(body, "weird") {
		t.Fatalf("raw values leaked: %s", body)
	}
	if !strings.Contains(body, `"state":"unknown"`) || !strings.Contains(body, `"reason":"other"`) {
		t.Fatalf("sanitize missing: %s", body)
	}

	// Rotation keeps only the newest rows.
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < connectionLogRows+20; i++ {
		if _, e = tx.Exec(`INSERT INTO connection_events(connection_id,time_ms,state,reason) VALUES('0123456789abcdef0123456789abcdef',?,'connected','sample_ok')`, now()); e != nil {
			t.Fatal(e)
		}
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	rec.RecordConnectionState("0123456789abcdef0123456789abcdef", "disconnected", "server_shutdown")
	deadline = time.Now().Add(2 * time.Second)
	for {
		var n int
		_ = s.db.QueryRow("SELECT count(*) FROM connection_events").Scan(&n)
		if n <= connectionLogRows {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rotation did not trim: %d", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestConnectionLogsFilters(t *testing.T) {
	s, get := newLogsServer(t)
	id := "0123456789abcdef0123456789abcdef"
	other := "ffffffffffffffffffffffffffffffff"
	if _, e := s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,'other','simulator','{}',0,0)`, other); e != nil {
		t.Fatal(e)
	}
	rows := []struct {
		conn  string
		state string
		ms    int64
	}{
		{id, "connecting", 1000},
		{id, "connected", 2000},
		{other, "connected", 3000},
		{other, "disconnected", 4000},
	}
	for _, r := range rows {
		if _, e := s.db.Exec(`INSERT INTO connection_events(connection_id,time_ms,state,reason) VALUES(?,?,?,'sample_ok')`, r.conn, r.ms, r.state); e != nil {
			t.Fatal(e)
		}
	}
	var page struct {
		Data struct {
			Items []struct {
				ConnectionID string `json:"connectionId"`
				State        string `json:"state"`
				TimeMs       int64  `json:"timeMs"`
			} `json:"items"`
			NextBefore any `json:"nextBefore"`
		} `json:"data"`
	}
	parse := func(query string) []struct {
		ConnectionID string `json:"connectionId"`
		State        string `json:"state"`
		TimeMs       int64  `json:"timeMs"`
	} {
		w := get("/logs", query)
		if w.Code != 200 {
			t.Fatalf("logs%s: %d %s", query, w.Code, w.Body)
		}
		if e := json.Unmarshal(w.Body.Bytes(), &page); e != nil {
			t.Fatal(e)
		}
		return page.Data.Items
	}
	if items := parse("?connectionId=" + id); len(items) != 2 {
		t.Fatalf("connection filter: %d", len(items))
	}
	if items := parse("?state=disconnected"); len(items) != 1 || items[0].ConnectionID != other {
		t.Fatalf("state filter: %+v", items)
	}
	if items := parse("?from=2500&to=4500"); len(items) != 2 {
		t.Fatalf("time filter: %+v", items)
	}
	if items := parse("?limit=1"); len(items) != 1 || page.Data.NextBefore == nil {
		t.Fatalf("limit: %+v %v", items, page.Data.NextBefore)
	}
	next := page.Data.NextBefore.(string)
	if items := parse("?limit=1&before=" + next); len(items) != 1 {
		t.Fatalf("cursor: %+v", items)
	}

	// Invalid filters carry field details and never fall through to a dump.
	for query, field := range map[string]string{
		"?connectionId=zz": "connectionId",
		"?state=weird":     "state",
		"?from=bad":        "from",
		"?limit=999":       "limit",
	} {
		w := get("/logs", query)
		if w.Code != 400 {
			t.Fatalf("invalid %s: %d %s", query, w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), `"field":"`+field+`"`) {
			t.Fatalf("missing detail %s: %s", query, w.Body)
		}
	}
}
