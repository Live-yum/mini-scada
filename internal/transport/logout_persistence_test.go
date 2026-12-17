package transport

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestLogoutDatabaseFailureCanBeRetried(t *testing.T) {
	h := newViewHarness(t)
	if _, err := h.s.db.Exec(`CREATE TRIGGER temporary_session_storage_error
		BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'synthetic storage failure'); END`); err != nil {
		t.Fatal(err)
	}

	logout := h.do(http.MethodPost, "/api/v1/auth/logout", nil, true)
	var envelope struct {
		Error struct{ Code string } `json:"error"`
	}
	if logout.Code != http.StatusInternalServerError || json.Unmarshal(logout.Body.Bytes(), &envelope) != nil ||
		envelope.Error.Code != "INTERNAL_ERROR" || len(logout.Header().Values("Set-Cookie")) != 0 {
		t.Fatalf("failed logout must report failure and preserve the browser cookie: status %d", logout.Code)
	}
	if read := h.do(http.MethodGet, "/api/v1/connections", nil, true); read.Code != http.StatusOK {
		t.Fatalf("same session cannot retry after failed deletion: %d", read.Code)
	}

	if _, err := h.s.db.Exec("DROP TRIGGER temporary_session_storage_error"); err != nil {
		t.Fatal(err)
	}
	logout = h.do(http.MethodPost, "/api/v1/auth/logout", nil, true)
	if logout.Code != http.StatusOK {
		t.Fatalf("logout after storage recovery: %d", logout.Code)
	}
	cookies := logout.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "session" || cookies[0].MaxAge >= 0 {
		t.Fatal("successful logout must expire the browser cookie")
	}
	if read := h.do(http.MethodGet, "/api/v1/connections", nil, true); read.Code != http.StatusUnauthorized {
		t.Fatalf("session still exists after successful retry: %d", read.Code)
	}
}
