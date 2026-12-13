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

func TestAuthenticationAndSimulator(t *testing.T) {
	db, err := sql.Open("sqlite", "file::memory:?cache=shared&_pragma=foreign_keys(1)")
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
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	handler := s.routes()
	call := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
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
		handler.ServeHTTP(w, req)
		return w
	}
	if w := call("GET", "/connections", nil, nil, ""); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := call("PUT", "/connections/0123456789abcdef0123456789abcdef/credentials", map[string]any{}, nil, ""); w.Code != 401 {
		t.Fatalf("anonymous credentials: %d", w.Code)
	}
	creds := map[string]string{"username": "admin", "password": "a long test password"}
	if w := call("POST", "/auth/setup", creds, nil, ""); w.Code != 200 {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	if w := call("POST", "/auth/setup", creds, nil, ""); w.Code != 409 {
		t.Fatalf("repeat setup: %d", w.Code)
	}
	w := call("POST", "/auth/login", creds, nil, "")
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	var login struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	cookie := w.Result().Cookies()[0]
	if w = call("PUT", "/connections/0123456789abcdef0123456789abcdef/credentials", map[string]any{}, cookie, ""); w.Code != 403 {
		t.Fatalf("credentials csrf: %d", w.Code)
	}
	for i := 0; i < 2; i++ {
		w = call("GET", "/auth/csrf", nil, cookie, "")
		var csrf struct {
			Data struct {
				Token string `json:"csrfToken"`
			} `json:"data"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &csrf) != nil || csrf.Data.Token != login.Data.CSRF {
			t.Fatalf("tab csrf %d: %d %s", i, w.Code, w.Body)
		}
	}
	if w = call("POST", "/connections", map[string]string{"name": "demo", "protocol": "simulator"}, cookie, ""); w.Code != 403 {
		t.Fatalf("csrf: %d", w.Code)
	}
	w = call("POST", "/connections", map[string]string{"name": "demo", "protocol": "simulator"}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	w = call("POST", "/points", map[string]any{"connectionId": created.Data.ID, "code": "T1", "name": "Temperature", "value": 42}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("point: %d %s", w.Code, w.Body)
	}
	var point struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &point)
	w = call("GET", "/points/export", nil, cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Temperature") || !strings.Contains(w.Body.String(), "protocol_options_json") {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	w = call("POST", "/connections/"+created.Data.ID+"/start", map[string]any{}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	w = call("POST", "/values/latest", map[string]any{"pointIds": []string{point.Data.ID}}, cookie, login.Data.CSRF)
	if !strings.Contains(w.Body.String(), `"value":42`) {
		t.Fatalf("sample: %s", w.Body)
	}
	w = call("POST", "/connections/"+created.Data.ID+"/stop", map[string]any{}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	w = call("POST", "/values/latest", map[string]any{"pointIds": []string{point.Data.ID}}, cookie, login.Data.CSRF)
	if !strings.Contains(w.Body.String(), `"quality":"unknown"`) {
		t.Fatalf("stopped: %s", w.Body)
	}
	w = call("DELETE", "/connections/"+created.Data.ID, map[string]any{"expectedVersion": 1}, cookie, login.Data.CSRF)
	if w.Code != 409 {
		t.Fatalf("delete referenced connection: %d %s", w.Code, w.Body)
	}
	w = call("DELETE", "/points/"+point.Data.ID, map[string]any{"expectedVersion": 1}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("archive point: %d %s", w.Code, w.Body)
	}
	w = call("DELETE", "/connections/"+created.Data.ID, map[string]any{"expectedVersion": 1}, cookie, login.Data.CSRF)
	if w.Code != 409 {
		t.Fatalf("delete connection with archived history: %d", w.Code)
	}
	w = call("POST", "/auth/password", map[string]string{"oldPassword": "wrong password", "newPassword": "another long password"}, cookie, login.Data.CSRF)
	if w.Code != 401 {
		t.Fatalf("old password: %d", w.Code)
	}
	w = call("POST", "/auth/password", map[string]string{"oldPassword": "a long test password", "newPassword": "another long password"}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("change password: %d %s", w.Code, w.Body)
	}
	w = call("GET", "/connections", nil, cookie, "")
	if w.Code != 401 {
		t.Fatalf("session survived password change: %d", w.Code)
	}
}
