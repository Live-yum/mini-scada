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

func TestMappingRouteAuthenticationAndBatchIsolation(t *testing.T) {
	db, err := sql.Open("sqlite", "file:mapping-auth-integration?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	server := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := server.routes()
	call := func(path string, payload any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1"+path, bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	credentials := map[string]string{"username": "admin", "password": "test-only-password-1974"}
	if res := call("/auth/setup", credentials, nil, ""); res.Code != 200 {
		t.Fatalf("setup: %d %s", res.Code, res.Body)
	}
	login := call("/auth/login", credentials, nil, "")
	if login.Code != 200 {
		t.Fatalf("login: %d %s", login.Code, login.Body)
	}
	var auth struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if err = json.Unmarshal(login.Body.Bytes(), &auth); err != nil {
		t.Fatal(err)
	}
	cookie := login.Result().Cookies()[0]
	batchA, batchB := strings.Repeat("a", 32), strings.Repeat("b", 32)
	fileA, fileB := strings.Repeat("c", 32), strings.Repeat("d", 32)
	screenA, candidate, point := strings.Repeat("e", 32), strings.Repeat("f", 32), strings.Repeat("1", 32)
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`, nil},
		{`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','p','p','p','{}','bool',0,0)`, []any{point}},
		{`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'MGP','editable','skip','staged',1,0,0),(?,'MGP','editable','skip','staged',1,0,0)`, []any{batchA, batchB}},
		{`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'a','a','h',1,'x','staged'),(?,?,'b','b','h',1,'x','staged')`, []any{fileA, batchA, fileB, batchB}},
		{`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'a','a',10,10,'h','staged')`, []any{screenA, fileA}},
		{`INSERT INTO import_candidates(id,import_screen_id,name,confidence,status) VALUES(?,?,'p','unknown','confirmed')`, []any{candidate, screenA}},
		{`INSERT INTO import_mappings(candidate_id,object_id,property,point_id,confirmed_ms) VALUES(?,'object','visible',?,0)`, []any{candidate, point}},
	}
	for _, s := range statements {
		if _, err = db.Exec(s.query, s.args...); err != nil {
			t.Fatal(err)
		}
	}
	payload := map[string]any{"expectedVersion": 1, "candidateId": candidate, "action": "revoke"}
	pathA, pathB := "/imports/"+batchA+"/mappings", "/imports/"+batchB+"/mappings"
	if res := call(pathA, payload, nil, ""); res.Code != 401 {
		t.Fatalf("anonymous: %d", res.Code)
	}
	if res := call(pathA, payload, cookie, ""); res.Code != 403 {
		t.Fatalf("missing CSRF: %d", res.Code)
	}
	if res := call(pathB, payload, cookie, auth.Data.CSRF); res.Code != 409 {
		t.Fatalf("cross-batch: %d %s", res.Code, res.Body)
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM import_mappings WHERE candidate_id=?`, candidate).Scan(&count); err != nil || count != 1 {
		t.Fatalf("cross-batch modified mapping: %d %v", count, err)
	}
	if res := call(pathA, payload, cookie, auth.Data.CSRF); res.Code != 200 {
		t.Fatalf("authorized revoke: %d %s", res.Code, res.Body)
	}
	var version int
	var status string
	if err = db.QueryRow(`SELECT version FROM import_batches WHERE id=?`, batchA).Scan(&version); err != nil || version != 2 {
		t.Fatalf("batch version: %d %v", version, err)
	}
	if err = db.QueryRow(`SELECT status FROM import_candidates WHERE id=?`, candidate).Scan(&status); err != nil || status != "pending" {
		t.Fatalf("candidate status: %s %v", status, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM import_mappings WHERE candidate_id=?`, candidate).Scan(&count); err != nil || count != 0 {
		t.Fatalf("mapping still present: %d %v", count, err)
	}
}
