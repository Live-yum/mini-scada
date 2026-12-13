package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

func newConnectionOpsServer(t *testing.T) (*sql.DB, *server, *gin.Engine) {
	t.Helper()
	db, e := sql.Open("sqlite", "file:connection-ops-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('11111111111111111111111111111111','Original','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,secret_blob,created_ms,updated_ms) VALUES('22222222222222222222222222222222','WithSecret','simulator','{}',X'0102',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('33333333333333333333333333333333','11111111111111111111111111111111','P1','Point 1','sim:1','{"kind":"constant","value":7}','float64',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connection_events(connection_id,time_ms,state,reason) VALUES('11111111111111111111111111111111',12345,'connected','sample_ok')`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+60000); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(s.auth)
	RegisterManagement(group, s)
	return db, s, router
}

func callConnectionOps(router *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	req.Header.Set("X-CSRF-Token", "csrf")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestConnectionStatusAndCopy(t *testing.T) {
	db, _, router := newConnectionOpsServer(t)
	defer db.Close()

	w := callConnectionOps(router, "GET", "/connections/11111111111111111111111111111111/status", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"disabled"`) || !strings.Contains(w.Body.String(), `"pointCount":1`) {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
	if w = callConnectionOps(router, "GET", "/connections/missing/status", nil); w.Code != 404 {
		t.Fatalf("missing status: %d", w.Code)
	}
	if w = callConnectionOps(router, "GET", "/connections/11111111111111111111111111111111/points", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"code":"P1"`) || !strings.Contains(w.Body.String(), `"total":1`) {
		t.Fatalf("connection points: %d %s", w.Code, w.Body)
	}
	if w = callConnectionOps(router, "GET", "/connections/11111111111111111111111111111111/logs", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"connected"`) {
		t.Fatalf("connection logs: %d %s", w.Code, w.Body)
	}

	// Copy keeps configuration but never copies the sealed secret and starts
	// disabled.
	w = callConnectionOps(router, "POST", "/connections/22222222222222222222222222222222/duplicate", map[string]any{})
	if w.Code != 200 {
		t.Fatalf("duplicate: %d %s", w.Code, w.Body)
	}
	var copyResult struct {
		Data struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		} `json:"data"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &copyResult); e != nil || copyResult.Data.ID == "" {
		t.Fatalf("duplicate body: %s", w.Body)
	}
	if copyResult.Data.Enabled || copyResult.Data.Name == "WithSecret" {
		t.Fatalf("copy defaults: %+v", copyResult.Data)
	}
	var secretCopied bool
	var copiedName, copiedProtocol string
	var copiedVersion int
	if e := db.QueryRow(`SELECT name,protocol,secret_blob IS NOT NULL,version FROM connections WHERE id=?`, copyResult.Data.ID).Scan(&copiedName, &copiedProtocol, &secretCopied, &copiedVersion); e != nil {
		t.Fatal(e)
	}
	if secretCopied || copiedProtocol != "simulator" || copiedVersion != 1 || copiedName == "" {
		t.Fatalf("copied row name=%q protocol=%q secret=%v version=%d", copiedName, copiedProtocol, secretCopied, copiedVersion)
	}
	// The source record is untouched.
	var sourceVersion int
	if e := db.QueryRow(`SELECT version FROM connections WHERE id='22222222222222222222222222222222'`).Scan(&sourceVersion); e != nil || sourceVersion != 1 {
		t.Fatalf("source version %d: %v", sourceVersion, e)
	}

	// A second copy gets a distinct, human-readable suffix.
	w = callConnectionOps(router, "POST", "/connections/22222222222222222222222222222222/duplicate", map[string]any{"name": "Custom copy"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Custom copy"`) {
		t.Fatalf("named copy: %d %s", w.Code, w.Body)
	}
	w = callConnectionOps(router, "POST", "/connections/22222222222222222222222222222222/duplicate", map[string]any{"name": "Custom copy"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Custom copy（副本 2）"`) {
		t.Fatalf("colliding copy: %d %s", w.Code, w.Body)
	}
	if w = callConnectionOps(router, "POST", "/connections/missing/duplicate", map[string]any{}); w.Code != 404 {
		t.Fatalf("missing duplicate: %d", w.Code)
	}
}

func TestBrowseRootDefault(t *testing.T) {
	if got := rootOrDefault(""); got != "i=85" {
		t.Fatalf("empty root = %q", got)
	}
	if got := rootOrDefault("ns=2;i=1"); got != "ns=2;i=1" {
		t.Fatalf("explicit root = %q", got)
	}
}

func TestHTTPCredentialsWriteOnly(t *testing.T) {
	t.Setenv("MINISCADA_MASTER_KEY", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	db, _, router := newConnectionOpsServer(t)
	defer db.Close()
	const id = "44444444444444444444444444444444"
	if _, e := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,'HTTP','http','{"url":"https://127.0.0.1:9/","timeoutMs":500,"allowedCidrs":["127.0.0.1/32"],"authMode":"none"}',0,0)`, id); e != nil {
		t.Fatal(e)
	}
	w := callConnectionOps(router, "PUT", "/connections/"+id+"/credentials", map[string]any{"expectedVersion": 1, "action": "replace", "mode": "bearer", "token": "secret-token"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"hasSecret":true`) || strings.Contains(w.Body.String(), "secret-token") {
		t.Fatalf("replace: %d %s", w.Code, w.Body)
	}
	w = callConnectionOps(router, "GET", "/connections/"+id, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"hasSecret":true`) || !strings.Contains(w.Body.String(), `"authMode":"bearer"`) || strings.Contains(w.Body.String(), "secret-token") {
		t.Fatalf("detail: %d %s", w.Code, w.Body)
	}
	if w = callConnectionOps(router, "PUT", "/connections/"+id+"/credentials", map[string]any{"expectedVersion": 2, "action": "replace", "mode": "basic", "username": "", "password": "p"}); w.Code != 400 {
		t.Fatalf("empty basic user: %d %s", w.Code, w.Body)
	}
	if w = callConnectionOps(router, "PUT", "/connections/"+id+"/credentials", map[string]any{"expectedVersion": 2, "action": "replace", "mode": "digest", "token": "t"}); w.Code != 400 {
		t.Fatalf("bad mode: %d %s", w.Code, w.Body)
	}
	w = callConnectionOps(router, "PUT", "/connections/"+id+"/credentials", map[string]any{"expectedVersion": 2, "action": "clear"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"hasSecret":false`) {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	w = callConnectionOps(router, "GET", "/connections/"+id, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"authMode":"none"`) || !strings.Contains(w.Body.String(), `"hasSecret":false`) {
		t.Fatalf("detail after clear: %d %s", w.Code, w.Body)
	}
	// Cleartext HTTP and non-MQTT/HTTP protocols are rejected.
	if _, e := db.Exec(`UPDATE connections SET options_json='{"url":"http://127.0.0.1:9/","timeoutMs":500,"allowedCidrs":["127.0.0.1/32"],"allowInsecure":true}' WHERE id=?`, id); e != nil {
		t.Fatal(e)
	}
	if w = callConnectionOps(router, "PUT", "/connections/"+id+"/credentials", map[string]any{"expectedVersion": 3, "action": "replace", "mode": "bearer", "token": "t"}); w.Code != 400 {
		t.Fatalf("plaintext credentials: %d %s", w.Code, w.Body)
	}
	if w = callConnectionOps(router, "PUT", "/connections/11111111111111111111111111111111/credentials", map[string]any{"expectedVersion": 1, "action": "replace", "mode": "bearer", "token": "t"}); w.Code != 400 {
		t.Fatalf("simulator credentials: %d %s", w.Code, w.Body)
	}
}

func TestConnectionTestAndRestart(t *testing.T) {
	db, s, router := newConnectionOpsServer(t)
	defer db.Close()

	// No collector: restart is unavailable, the simulator probe still reports
	// success.
	if w := callConnectionOps(router, "POST", "/connections/11111111111111111111111111111111/restart", map[string]any{}); w.Code != 409 {
		t.Fatalf("restart disabled: %d %s", w.Code, w.Body)
	}
	if _, e := db.Exec(`UPDATE connections SET enabled=1 WHERE id='11111111111111111111111111111111'`); e != nil {
		t.Fatal(e)
	}
	if w := callConnectionOps(router, "POST", "/connections/11111111111111111111111111111111/restart", map[string]any{}); w.Code != 503 {
		t.Fatalf("restart without collector: %d %s", w.Code, w.Body)
	}
	w := callConnectionOps(router, "POST", "/connections/11111111111111111111111111111111/test", map[string]any{})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) || !strings.Contains(w.Body.String(), `"protocol":"simulator"`) {
		t.Fatalf("simulator probe: %d %s", w.Code, w.Body)
	}

	// A real collector can restart an enabled simulator connection; the
	// unauthenticated point of failure is a Modbus probe that is reported as a
	// normal failed test, not a 500.
	c := collector.New()
	defer c.Close()
	s.collector = c
	if e := c.Sync(context.Background(), db); e != nil {
		t.Fatal(e)
	}
	w = callConnectionOps(router, "POST", "/connections/11111111111111111111111111111111/restart", map[string]any{})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"11111111111111111111111111111111"`) {
		t.Fatalf("restart: %d %s", w.Code, w.Body)
	}
	w = callConnectionOps(router, "GET", "/connections/11111111111111111111111111111111/status", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"state":"disabled"`) {
		t.Fatalf("running status: %d %s", w.Code, w.Body)
	}

	if _, e := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('tcp','TCP','modbus_tcp','{"host":"127.0.0.1","port":1,"timeoutMs":200}',0,0)`); e != nil {
		t.Fatal(e)
	}
	w = callConnectionOps(router, "POST", "/connections/tcp/test", map[string]any{})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatalf("unreachable probe: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "password") {
		t.Fatalf("probe leaked configuration: %s", w.Body)
	}
}

func TestOPCUACredentialsRequireSignAndEncrypt(t *testing.T) {
	db, _, router := newConnectionOpsServer(t)
	defer db.Close()
	id := strings.Repeat("4", 32)
	if _, err := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,'opc','opcua','{"endpoint":"opc.tcp://127.0.0.1:4840","timeoutMs":1000,"allowInsecure":true}',0,0)`, id); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	w := callConnectionOps(router, "PUT", "/connections/"+id+"/credentials", map[string]any{"expectedVersion": 1, "action": "replace", "username": "u", "password": "p", "clientKey": "dummy"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "签名加密") {
		t.Fatalf("insecure OPC UA credentials accepted: %d %s", w.Code, w.Body)
	}
}
