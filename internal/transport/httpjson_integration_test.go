package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

func TestHTTPJSONCollectionLifecycle(t *testing.T) {
	var bad atomic.Bool
	var wrongMethod atomic.Bool
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			wrongMethod.Store(true)
		}
		if bad.Load() {
			http.Error(w, "offline", 503)
			return
		}
		_, _ = w.Write([]byte(`{"sensor":{"temperature":42.5}}`))
	}))
	defer source.Close()
	db, e := sql.Open("sqlite", "file:http-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	manager := collector.New()
	defer manager.Close()
	server := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: manager}
	handler := server.routes()
	var cookie *http.Cookie
	csrf := ""
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(raw))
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
	expect := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("API: %d %s", w.Code, w.Body)
		}
	}
	credentials := map[string]string{"username": "admin", "password": "a long test password"}
	expect(request("POST", "/auth/setup", credentials))
	w := request("POST", "/auth/login", credentials)
	expect(w)
	cookie = w.Result().Cookies()[0]
	var login struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &login)
	csrf = login.Data.CSRF
	options := map[string]any{"url": source.URL, "timeoutMs": 500, "allowedCidrs": []string{"127.0.0.1/32"}, "allowInsecure": true}
	w = request("POST", "/connections", map[string]any{"name": "http test", "protocol": "http", "options": options})
	expect(w)
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	w = request("POST", "/points", map[string]any{"connectionId": created.Data.ID, "code": "TEMP", "name": "Temperature", "type": "float64", "source": map[string]any{"jsonPath": "sensor.temperature"}, "scanMs": 100})
	expect(w)
	var point struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &point)
	expect(request("POST", "/connections/"+created.Data.ID+"/start", map[string]any{}))
	latest := func() map[string]any {
		t.Helper()
		w := request("POST", "/values/latest", map[string]any{"pointIds": []string{point.Data.ID}})
		expect(w)
		var result struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &result)
		if len(result.Data.Items) != 1 {
			t.Fatalf("latest %s", w.Body)
		}
		return result.Data.Items[0]
	}
	wait := func(quality string) map[string]any {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			v := latest()
			if v["quality"] == quality {
				return v
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("quality did not become %s: %v", quality, latest())
		return nil
	}
	if v := wait("good"); v["value"] != 42.5 {
		t.Fatalf("unexpected value %v", v)
	}
	bad.Store(true)
	if v := wait("bad"); v["value"] != nil {
		t.Fatalf("bad value %v", v)
	}
	expect(request("POST", "/connections/"+created.Data.ID+"/stop", map[string]any{}))
	wait("unknown")
	if wrongMethod.Load() {
		t.Fatal("HTTP driver sent non-GET request")
	}
	options["url"] = source.URL + "/?token=secret"
	w = request("POST", "/connections", map[string]any{"name": "query", "protocol": "http", "options": options})
	if w.Code != 400 {
		t.Fatalf("query URL accepted: %d", w.Code)
	}
	options["url"] = source.URL
	options["password"] = "secret"
	w = request("POST", "/connections", map[string]any{"name": "credentials", "protocol": "http", "options": options})
	if w.Code != 400 {
		t.Fatalf("password accepted: %d", w.Code)
	}
}
