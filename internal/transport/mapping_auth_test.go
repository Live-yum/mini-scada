package transport

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestMappingRequiresSessionAndCSRF(t *testing.T) {
	db := auditFixture(t)
	handler := (&server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}).routes()
	call := func(path string, payload any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest("POST", "http://localhost/api/v1"+path, bytes.NewReader(body))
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
	credentials := map[string]string{"username": "admin", "password": "test-only-password-1974"}
	if w := call("/auth/setup", credentials, nil, ""); w.Code != 200 {
		t.Fatalf("setup %d", w.Code)
	}
	login := call("/auth/login", credentials, nil, "")
	if login.Code != 200 {
		t.Fatalf("login %d", login.Code)
	}
	var auth struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &auth); err != nil {
		t.Fatal(err)
	}
	cookie := login.Result().Cookies()[0]
	path := "/imports/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/mappings"
	body := map[string]any{"expectedVersion": 1, "candidateId": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "action": "confirm", "objectId": "valve", "property": "visible", "pointId": "cccccccccccccccccccccccccccccccc"}
	if w := call(path, body, nil, ""); w.Code != 401 {
		t.Fatalf("anonymous %d", w.Code)
	}
	if w := call(path, body, cookie, ""); w.Code != 403 {
		t.Fatalf("missing CSRF %d", w.Code)
	}
	if w := call(path, body, cookie, auth.Data.CSRF); w.Code != 409 {
		t.Fatalf("authorized route did not validate candidate: %d %s", w.Code, w.Body)
	}
}
