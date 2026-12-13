package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

func TestModbusHTTPCollectionLifecycle(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var failRead atomic.Bool
	var illegal atomic.Bool
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			go func() {
				defer conn.Close()
				request := make([]byte, 12)
				if _, e := io.ReadFull(conn, request); e != nil {
					return
				}
				if request[7] != 3 {
					illegal.Store(true)
					return
				}
				if failRead.Load() {
					return
				}
				_, _ = conn.Write([]byte{request[0], request[1], 0, 0, 0, 7, request[6], 3, 4, 0x42, 0x28, 0, 0})
			}()
		}
	}()
	db, err := sql.Open("sqlite", "file:modbus-http?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	manager := collector.New()
	defer manager.Close()
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: manager}
	router := s.routes()
	var cookie *http.Cookie
	csrf := ""
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	expect := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("API %d: %s", w.Code, w.Body)
		}
	}
	creds := map[string]string{"username": "admin", "password": "a long test password"}
	expect(request("POST", "/auth/setup", creds))
	w := request("POST", "/auth/login", creds)
	expect(w)
	cookie = w.Result().Cookies()[0]
	var auth struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &auth); err != nil {
		t.Fatal(err)
	}
	csrf = auth.Data.CSRF
	host, portString, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portString)
	w = request("POST", "/connections", map[string]any{"name": "isolated test", "protocol": "modbus_tcp", "options": map[string]any{"host": host, "port": port, "timeoutMs": 200}})
	expect(w)
	var conn struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &conn); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/points", map[string]any{"connectionId": conn.Data.ID, "code": "test-1", "name": "temperature", "scanMs": 100, "source": map[string]any{"unit": 1, "area": "holding", "address": 10, "type": "float32", "order": "ABCD"}})
	expect(w)
	var point struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &point); err != nil {
		t.Fatal(err)
	}
	expect(request("POST", "/connections/"+conn.Data.ID+"/start", map[string]any{}))
	latest := func() map[string]any {
		t.Helper()
		w := request("POST", "/values/latest", map[string]any{"pointIds": []string{point.Data.ID}})
		expect(w)
		var v struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || len(v.Data.Items) != 1 {
			t.Fatalf("latest: %s %v", w.Body, err)
		}
		return v.Data.Items[0]
	}
	waitQuality := func(q string) map[string]any {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			v := latest()
			if v["quality"] == q {
				return v
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("quality did not become %s: %v", q, latest())
		return nil
	}
	if v := waitQuality("good"); v["value"] != float64(42) {
		t.Fatalf("value: %v", v)
	}
	failRead.Store(true)
	if v := waitQuality("bad"); v["value"] != nil {
		t.Fatalf("bad value: %v", v)
	}
	expect(request("POST", "/connections/"+conn.Data.ID+"/stop", map[string]any{}))
	waitQuality("unknown")
	if illegal.Load() {
		t.Fatal("unexpected non-read Modbus command")
	}
	listener.Close()
	<-finished
}
