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

func TestManagementVersionAndValidation(t *testing.T) {
	db, e := sql.Open("sqlite", "file:management-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	statements := []string{`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('conn','Original','modbus_tcp','{"host":"127.0.0.1","port":502,"timeoutMs":1000}',0,0)`, `INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('other','Other','simulator','{}',0,0)`, `INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('point','conn','p','Point','1/holding/1/float32/ABCD','{"unit":1,"area":"holding","address":1,"type":"float32","order":"ABCD"}','float32',0,0)`}
	for _, q := range statements {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	for _, q := range []string{`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('screen','screen','screen','screen','editable',0,0)`, `INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms) VALUES('revision','screen',1,'{}','hash',0)`, `INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES('revision','object','value','point')`} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+60000); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(s.auth)
	RegisterManagement(group, s)
	call := func(method, path string, body any, authenticated bool) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if authenticated {
			req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
			req.Header.Set("X-CSRF-Token", "csrf")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	if w := call("GET", "/connections/conn", nil, false); w.Code != 401 {
		t.Fatalf("anonymous detail %d", w.Code)
	}
	if w := call("PATCH", "/connections/conn", map[string]any{"expectedVersion": 1, "name": "Edited", "options": map[string]any{"host": "127.0.0.2", "port": 503, "timeoutMs": 2000}}, true); w.Code != 200 {
		t.Fatalf("edit connection: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/connections/conn", map[string]any{"expectedVersion": 1, "name": "Stale"}, true); w.Code != 409 {
		t.Fatalf("stale connection: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/connections/conn", map[string]any{"expectedVersion": 2, "options": map[string]any{"host": "host", "port": 502, "timeoutMs": 1000, "password": "secret"}}, true); w.Code != 400 {
		t.Fatalf("unknown options: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/connections/conn", map[string]any{"expectedVersion": 2, "name": "Other"}, true); w.Code != 409 {
		t.Fatalf("duplicate name: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/points/point", map[string]any{"expectedVersion": 1, "name": "New name", "scanMs": 500, "source": map[string]any{"unit": 1, "area": "holding", "address": 2, "type": "float32", "order": "ABCD"}}, true); w.Code != 200 {
		t.Fatalf("edit point: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/points/point", map[string]any{"expectedVersion": 1, "name": "Stale"}, true); w.Code != 409 {
		t.Fatalf("stale point: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/points/point", map[string]any{"expectedVersion": 2, "source": map[string]any{"unit": 1, "area": "holding", "address": 2, "type": "int32", "order": "ABCD"}}, true); w.Code != 400 {
		t.Fatalf("type change: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/points/point", map[string]any{"expectedVersion": 2, "type": "int32"}, true); w.Code != 400 {
		t.Fatalf("immutable type: %d %s", w.Code, w.Body)
	}
	if w := call("PATCH", "/points/point", map[string]any{"expectedVersion": 2, "connectionId": "other"}, true); w.Code != 400 {
		t.Fatalf("immutable connection: %d %s", w.Code, w.Body)
	}
	var bindings int
	if e = db.QueryRow(`SELECT count(*) FROM version_bindings WHERE point_id='point' AND version_id='revision'`).Scan(&bindings); e != nil || bindings != 1 {
		t.Fatalf("binding changed: %d %v", bindings, e)
	}
	if w := call("GET", "/points/point/references", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"versionId":"revision"`) {
		t.Fatalf("references: %d %s", w.Code, w.Body)
	}
	var name, key string
	var version int
	if e = db.QueryRow(`SELECT name,source_key,version FROM points WHERE id='point'`).Scan(&name, &key, &version); e != nil || name != "New name" || key != "1/holding/2/float32/ABCD" || version != 2 {
		t.Fatalf("persisted point %q %q %d: %v", name, key, version, e)
	}
	if w := call("GET", "/points/point", nil, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"version":2`) {
		t.Fatalf("point detail: %d %s", w.Code, w.Body)
	}
	results := make(chan int, 2)
	for _, name := range []string{"Concurrent A", "Concurrent B"} {
		go func(name string) {
			results <- call("PATCH", "/points/point", map[string]any{"expectedVersion": 2, "name": name}, true).Code
		}(name)
	}
	a, b := <-results, <-results
	if !((a == 200 && b == 409) || (a == 409 && b == 200)) {
		t.Fatalf("concurrent edits: %d %d", a, b)
	}
}
