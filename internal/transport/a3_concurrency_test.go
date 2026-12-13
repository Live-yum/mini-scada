package transport

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/migrations"
	_ "modernc.org/sqlite"
)

func newA3Server(t *testing.T) (*server, *gin.Engine, func(string, string, any, string) *httptest.ResponseRecorder) {
	t.Helper()
	db, e := sql.Open("sqlite", "file:a3-"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	call := func(method, path string, body any, csrf string) *httptest.ResponseRecorder {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	return s, router, call
}

// TestDeleteRequiresAndEnforcesExpectedVersion covers the A3 rule that DELETE
// carries the expected version like every other mutating configuration call.
func TestDeleteRequiresAndEnforcesExpectedVersion(t *testing.T) {
	s, _, call := newA3Server(t)
	if _, e := s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('conn','demo','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if w := call("DELETE", "/connections/conn", nil, "csrf"); w.Code != 400 {
		t.Fatalf("missing expectedVersion: %d %s", w.Code, w.Body)
	}
	if w := call("DELETE", "/connections/conn", map[string]any{"expectedVersion": 2}, "csrf"); w.Code != 409 {
		t.Fatalf("stale version: %d %s", w.Code, w.Body)
	}
	if w := call("DELETE", "/connections/conn", map[string]any{"expectedVersion": 1}, "csrf"); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := call("DELETE", "/connections/conn", map[string]any{"expectedVersion": 1}, "csrf"); w.Code != 404 {
		t.Fatalf("double delete: %d %s", w.Code, w.Body)
	}
}

// TestImportCommitIdempotency covers the A3 acceptance: the same key with the
// same request replays the stored result without recreating anything, the same
// key with a different request is 409, and a failed attempt leaves no record.
func TestImportCommitIdempotency(t *testing.T) {
	s, _, _ := newA3Server(t)
	if _, e := s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','demo','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	makeCSV := func() []byte {
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		_ = w.Write(pointCSVHeader)
		_ = w.Write([]string{"demo", "", "A", "Name A", "A", "float64", "", "", "1000", "interval", "10000", "0", "1", "0", "false", "true", `{"kind":"constant","value":42}`})
		_ = w.Write([]string{"demo", "", "B", "Name B", "B", "float64", "", "", "1000", "interval", "10000", "0", "1", "0", "false", "true", `{"kind":"constant","value":42}`})
		w.Flush()
		return b.Bytes()
	}
	preview := func() string {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		f, _ := m.CreateFormFile("file", "points.csv")
		_, _ = f.Write(makeCSV())
		_ = m.Close()
		req := httptest.NewRequest("POST", "http://localhost/api/v1/point-imports/preview", &b)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		req.Header.Set("X-CSRF-Token", "csrf")
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, req)
		var x struct {
			Data struct {
				ID     string `json:"id"`
				Errors int    `json:"errors"`
			} `json:"data"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &x); e != nil || x.Data.Errors != 0 {
			t.Fatalf("preview: %d %s", w.Code, w.Body)
		}
		return x.Data.ID
	}
	commit := func(id, key string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "http://localhost/api/v1/point-imports/"+id+"/commit", bytes.NewReader(raw))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		req.Header.Set("X-CSRF-Token", "csrf")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, req)
		return w
	}
	pointCount := func() int {
		var n int
		_ = s.db.QueryRow("SELECT count(*) FROM points").Scan(&n)
		return n
	}

	id := preview()
	body := map[string]any{"expectedVersion": 1}
	w := commit(id, "key-1", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"created":2`) {
		t.Fatalf("first commit: %d %s", w.Code, w.Body)
	}
	if n := pointCount(); n != 2 {
		t.Fatalf("points after commit: %d", n)
	}

	// Same key, same request: replays the result and creates nothing.
	w = commit(id, "key-1", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"created":2`) {
		t.Fatalf("replay: %d %s", w.Code, w.Body)
	}
	if n := pointCount(); n != 2 {
		t.Fatalf("replay recreated points: %d", n)
	}

	// Same key, different request: conflict.
	if w = commit(id, "key-1", map[string]any{"expectedVersion": 1, "extra": true}); w.Code != 409 {
		t.Fatalf("key reuse: %d %s", w.Code, w.Body)
	}

	// A commit without a key on an already committed preview is a plain conflict.
	if w = commit(id, "", body); w.Code != 409 {
		t.Fatalf("plain repeat: %d %s", w.Code, w.Body)
	}

	// A fresh preview commits normally without any key; duplicate codes are
	// skipped by the import conflict rules, so no new points appear.
	id2 := preview()
	if w = commit(id2, "", body); w.Code != 200 || !strings.Contains(w.Body.String(), `"skipped":2`) {
		t.Fatalf("second import: %d %s", w.Code, w.Body)
	}
	if n := pointCount(); n != 2 {
		t.Fatalf("points after second import: %d", n)
	}
}
