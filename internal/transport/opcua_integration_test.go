package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	opcserver "github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"
	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

func TestOPCUAHTTPCollectionLifecycle(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(l.Addr().String())
	port, _ := strconv.Atoi(portText)
	l.Close()
	simulator := opcserver.New(opcserver.EndPoint("127.0.0.1", port), opcserver.EnableSecurity("None", ua.MessageSecurityModeNone), opcserver.EnableAuthMode(ua.UserTokenTypeAnonymous))
	ns := opcserver.NewMapNamespace(simulator, "urn:mini-scada-e2e")
	ns.Data["Temperature"] = float64(42.5)
	if err = simulator.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer simulator.Close()
	db, err := sql.Open("sqlite", "file:opcua-http?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	opts := map[string]any{"endpoint": fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), "timeoutMs": 2000}
	w = request("POST", "/connections", map[string]any{"name": "rejected", "protocol": "opcua", "options": opts})
	if w.Code != 400 {
		t.Fatalf("implicit insecure accepted: %d %s", w.Code, w.Body)
	}
	opts["allowInsecure"] = true
	w = request("POST", "/connections", map[string]any{"name": "isolated opc", "protocol": "opcua", "options": opts})
	expect(w)
	var conn struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &conn); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/connections/"+conn.Data.ID+"/browse", map[string]any{"nodeId": "i=2253", "depth": 1, "limit": 20})
	expect(w)
	if !bytes.Contains(w.Body.Bytes(), []byte(`"nodes"`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"nodeId"`)) {
		t.Fatalf("browse: %s", w.Body)
	}
	w = request("POST", "/connections/"+conn.Data.ID+"/browse", map[string]any{"nodeId": "i=2253", "all": true})
	expect(w)
	if !bytes.Contains(w.Body.Bytes(), []byte("Variable")) || bytes.Contains(w.Body.Bytes(), []byte("NodeClassObject")) {
		t.Fatalf("all variables: %.400s", w.Body.String())
	}
	bulk := "/connections/" + conn.Data.ID + "/import-points"
	item := map[string]any{"code": "bulk", "name": "bulk", "type": "float64", "source": map[string]any{"namespaceUri": "urn:mini-scada-e2e", "identifier": "s=Other"}}
	if w = request("POST", bulk, map[string]any{"items": []any{item, map[string]any{}}}); w.Code != 400 {
		t.Fatalf("mixed invalid batch: %d", w.Code)
	}
	w = request("POST", bulk, map[string]any{"items": []any{item, item}})
	expect(w)
	if !bytes.Contains(w.Body.Bytes(), []byte(`"created":1`)) || !bytes.Contains(w.Body.Bytes(), []byte(`"skipped":1`)) {
		t.Fatalf("rollback and deduplicate: %s", w.Body)
	}
	if w = request("POST", "/connections/"+conn.Data.ID+"/browse", map[string]any{"depth": 9}); w.Code != 400 {
		t.Fatalf("browse depth: %d %s", w.Code, w.Body)
	}
	if w = request("POST", "/connections/"+conn.Data.ID+"/discover-cancel", map[string]any{}); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"cancelled"`)) {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	if w = request("POST", "/connections/missing/browse", map[string]any{}); w.Code != 404 {
		t.Fatalf("missing browse: %d", w.Code)
	}
	w = request("POST", "/points", map[string]any{"connectionId": conn.Data.ID, "code": "opc-1", "name": "temperature", "type": "float64", "scanMs": 100, "source": map[string]any{"namespaceUri": "urn:mini-scada-e2e", "identifier": "s=Temperature"}})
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
	until := time.Now().Add(5 * time.Second)
	var v map[string]any
	for time.Now().Before(until) {
		v = latest()
		if v["quality"] == "good" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if v["quality"] != "good" || v["value"] != 42.5 || v["source"] != "opcua" {
		t.Fatalf("sample: %v", v)
	}
	expect(request("POST", "/connections/"+conn.Data.ID+"/stop", map[string]any{}))
	if v = latest(); v["quality"] != "unknown" {
		t.Fatalf("stopped: %v", v)
	}
}
