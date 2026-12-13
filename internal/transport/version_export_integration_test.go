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
	"mini-scada/internal/scada"
	_ "modernc.org/sqlite"
)

func TestVersionExportRequiresSessionAndCSRF(t *testing.T) {
	db, err := sql.Open("sqlite", "file:version-export-auth?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	if err = json.Unmarshal(login.Body.Bytes(), &auth); err != nil {
		t.Fatal(err)
	}
	cookie := login.Result().Cookies()[0]
	created := call("/screens", map[string]string{"name": "export", "slug": "export", "mode": "editable"}, cookie, auth.Data.CSRF)
	if created.Code != 200 {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	var screen struct {
		Data struct {
			ID    string `json:"id"`
			Draft string `json:"draftVersionId"`
		} `json:"data"`
	}
	if err = json.Unmarshal(created.Body.Bytes(), &screen); err != nil {
		t.Fatal(err)
	}
	screen.Data.Draft, err = (scada.Service{DB: db}).SaveDraft(screen.Data.ID, 1, []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[],"assets":[],"objects":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	path := "/screens/" + screen.Data.ID + "/export"
	body := map[string]string{"versionId": screen.Data.Draft}
	if w := call(path, body, nil, ""); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := call(path, body, cookie, ""); w.Code != 403 {
		t.Fatalf("csrf: %d", w.Code)
	}
	if w := call(path, body, cookie, auth.Data.CSRF); w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
}
