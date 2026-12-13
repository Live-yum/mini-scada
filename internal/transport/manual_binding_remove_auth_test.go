package transport

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mini-scada/migrations"
)

func TestBindingRemovalRequiresSessionAndCSRF(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(strings.TrimPrefix(migrations.Initial, "\ufeff")); err != nil {
		t.Fatal(err)
	}
	token, csrf := "test-session-token", "test-csrf-token"
	if _, err = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash(token), hash(csrf), now(), now()+60000); err != nil {
		t.Fatal(err)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}}
	r := s.routes()
	path := "/api/v1/screens/" + strings.Repeat("a", 32) + "/bindings/remove"
	call := func(cookie, csrfValue string) int {
		req := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(`{}`))
		req.RemoteAddr = "127.0.0.1:1234"
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "session", Value: cookie})
		}
		if csrfValue != "" {
			req.Header.Set("X-CSRF-Token", csrfValue)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	if got := call("", ""); got != 401 {
		t.Fatalf("anonymous request: %d", got)
	}
	if got := call(token, ""); got != 403 {
		t.Fatalf("missing CSRF: %d", got)
	}
	if got := call(token, csrf); got != 400 {
		t.Fatalf("authorized invalid body: %d", got)
	}
}
