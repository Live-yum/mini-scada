package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func mqttLimitTestServer(t *testing.T) (*sql.DB, *gin.Engine) {
	t.Helper()
	db, e := sql.Open("sqlite", "file:mqtt-limit-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	cleanup := func() { _ = db.Close() }
	t.Cleanup(cleanup)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\uFEFF")); e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{
		`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('mqttconn','M','mqtt','{"broker":"tcp://127.0.0.1:1","timeoutMs":500,"allowInsecure":true,"maxPoints":2}',0,0)`,
		`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('simconn','S','simulator','{}',0,0)`,
		`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p1','mqttconn','a','A','{"topic":"plant/a","jsonPath":"v"}','{"topic":"plant/a","jsonPath":"v"}','float64',0,0)`,
		`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p2','mqttconn','b','B','{"topic":"plant/b","jsonPath":"v"}','{"topic":"plant/b","jsonPath":"v"}','float64',0,0)`,
	} {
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
	group.POST("/points", s.createPoint)
	RegisterManagement(group, s)
	return db, router
}

func mqttLimitCall(router *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	req.Header.Set("X-CSRF-Token", "csrf")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestMQTTPointCreationRejectsOverLimit(t *testing.T) {
	_, router := mqttLimitTestServer(t)
	body := map[string]any{
		"connectionId": "mqttconn",
		"code":         "c",
		"name":         "C",
		"source":       map[string]any{"topic": "plant/c", "jsonPath": "v"},
		"type":         "float64",
		"scanMs":       1000,
	}
	w := mqttLimitCall(router, "POST", "/points", body)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "POINT_LIMIT") {
		t.Fatalf("over-limit create: %d %s", w.Code, w.Body.String())
	}
}

func TestMQTTPointCreationAllowsWithinLimit(t *testing.T) {
	db, router := mqttLimitTestServer(t)
	if _, e := db.Exec(`UPDATE connections SET options_json='{"broker":"tcp://127.0.0.1:1","timeoutMs":500,"allowInsecure":true,"maxPoints":3}' WHERE id='mqttconn'`); e != nil {
		t.Fatal(e)
	}
	body := map[string]any{
		"connectionId": "mqttconn",
		"code":         "c",
		"name":         "C",
		"source":       map[string]any{"topic": "plant/c", "jsonPath": "v"},
		"type":         "float64",
		"scanMs":       1000,
	}
	w := mqttLimitCall(router, "POST", "/points", body)
	if w.Code != 200 {
		t.Fatalf("within-limit create: %d %s", w.Code, w.Body.String())
	}
}

// TestMQTTPointCreationConcurrentLimitIsAtomic fires more creations than the
// connection has free slots at the same time. The ceiling check and the INSERT
// must be atomic per connection: the pre-check alone can be passed by several
// requests, so the transaction re-check has to roll the losers back with 409
// instead of letting the connection exceed its configured maxPoints (which the
// collector would then have to reject at runtime).
func TestMQTTPointCreationConcurrentLimitIsAtomic(t *testing.T) {
	db, router := mqttLimitTestServer(t)
	if _, e := db.Exec(`UPDATE connections SET options_json='{"broker":"tcp://127.0.0.1:1","timeoutMs":500,"allowInsecure":true,"maxPoints":4}' WHERE id='mqttconn'`); e != nil {
		t.Fatal(e)
	}
	const attempts = 10 // two free slots (two points already exist) against ten writers
	var wg sync.WaitGroup
	codes := make([]int, attempts)
	bodies := make([]string, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := mqttLimitCall(router, "POST", "/points", map[string]any{
				"connectionId": "mqttconn",
				"code":         fmt.Sprintf("c%d", i),
				"name":         fmt.Sprintf("C%d", i),
				"source":       map[string]any{"topic": fmt.Sprintf("plant/c%d", i), "jsonPath": "v"},
				"type":         "float64",
				"scanMs":       1000,
			})
			codes[i], bodies[i] = w.Code, w.Body.String()
		}(i)
	}
	wg.Wait()
	created := 0
	for i, code := range codes {
		switch code {
		case 200:
			created++
		case 409:
			if !strings.Contains(bodies[i], "POINT_LIMIT") {
				t.Fatalf("rejected create %d without POINT_LIMIT: %s", i, bodies[i])
			}
		default:
			t.Fatalf("concurrent create %d: %d %s", i, code, bodies[i])
		}
	}
	if created != 2 {
		t.Fatalf("concurrent creates succeeded %d times, want exactly 2 free slots", created)
	}
	var stored int
	if e := db.QueryRow(`SELECT count(*) FROM points WHERE connection_id='mqttconn' AND archived=0`).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if stored != 4 {
		t.Fatalf("stored points = %d, want the configured ceiling 4", stored)
	}
}

func TestMQTTPreviewRejectsNonMQTTAndBadParams(t *testing.T) {
	_, router := mqttLimitTestServer(t)
	if w := mqttLimitCall(router, "POST", "/connections/simconn/mqtt-preview", map[string]any{}); w.Code != 400 {
		t.Fatalf("non-MQTT preview: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []map[string]any{
		{"maxMessages": 0, "windowMs": 100},
		{"maxMessages": 100, "windowMs": 5000},
		{"maxMessages": 10, "windowMs": 999999},
	} {
		if w := mqttLimitCall(router, "POST", "/connections/mqttconn/mqtt-preview", body); w.Code != 400 {
			t.Fatalf("bad preview params %+v: %d %s", body, w.Code, w.Body.String())
		}
	}
}
