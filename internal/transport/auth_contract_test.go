package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"mini-scada/migrations"
	_ "modernc.org/sqlite"
)

// TestAUTH01AuthenticationMatrix covers the AUTH-01 acceptance: no default
// credentials, unauthenticated/cross-origin/bad-CSRF rejection, logout,
// password change and expiry killing API and WebSocket access, and no
// credential leakage into logs or exports.
func TestAUTH01AuthenticationMatrix(t *testing.T) {
	db, e := sql.Open("sqlite", "file:auth01?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(strings.TrimPrefix(migrations.Initial, "\ufeff")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('0123456789abcdef0123456789abcdef','demo','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	call := func(method, path string, body any, cookie *http.Cookie, csrf string, origin string) *httptest.ResponseRecorder {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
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
	const secret = "a very long admin password"

	// No default credentials: login before setup fails.
	if w := call("POST", "/auth/login", map[string]string{"username": "root", "password": secret}, nil, "", ""); w.Code != 401 {
		t.Fatalf("pre-setup login: %d %s", w.Code, w.Body)
	}
	// Setup is one-shot.
	if w := call("POST", "/auth/setup", map[string]string{"username": "root", "password": secret}, nil, "", ""); w.Code != 200 {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	if w := call("POST", "/auth/setup", map[string]string{"username": "root", "password": secret}, nil, "", ""); w.Code != 409 {
		t.Fatalf("second setup: %d %s", w.Code, w.Body)
	}

	// Unauthenticated API access is rejected.
	if w := call("GET", "/connections", nil, nil, "", ""); w.Code != 401 {
		t.Fatalf("unauth: %d", w.Code)
	}
	// Cross-Origin login is rejected.
	if w := call("POST", "/auth/login", map[string]string{"username": "root", "password": secret}, nil, "", "http://evil.example"); w.Code != 403 {
		t.Fatalf("cross origin: %d %s", w.Code, w.Body)
	}
	// Login without Origin (non-browser) is allowed and rate-limited separately.
	w := call("POST", "/auth/login", map[string]string{"username": "root", "password": secret}, nil, "", "")
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	session := w.Result().Cookies()[0]
	var login struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &login)
	csrf := login.Data.CSRF

	// Wrong CSRF is rejected.
	if w = call("POST", "/connections", map[string]any{"name": "x", "protocol": "simulator"}, session, "wrong", ""); w.Code != 403 {
		t.Fatalf("bad csrf: %d %s", w.Code, w.Body)
	}

	// Expiry kills API access.
	expired := &http.Cookie{Name: "session", Value: "expired-token"}
	if _, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("expired-token"), hash("x"), now(), now()-1000); e != nil {
		t.Fatal(e)
	}
	if w = call("GET", "/connections", nil, expired, "", ""); w.Code != 401 {
		t.Fatalf("expired session: %d", w.Code)
	}

	// Password change invalidates every session and the old cookie dies.
	if w = call("POST", "/auth/password", map[string]string{"oldPassword": secret, "newPassword": "another very long password"}, session, csrf, ""); w.Code != 200 {
		t.Fatalf("password change: %d %s", w.Code, w.Body)
	}
	if w = call("GET", "/connections", nil, session, "", ""); w.Code != 401 {
		t.Fatalf("session after password change: %d", w.Code)
	}
	var sessions int
	_ = db.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions)
	if sessions != 0 {
		t.Fatalf("sessions after password change: %d", sessions)
	}
	// The new password works, the old one does not.
	if w = call("POST", "/auth/login", map[string]string{"username": "root", "password": secret}, nil, "", ""); w.Code != 401 {
		t.Fatalf("old password accepted: %d", w.Code)
	}
	w = call("POST", "/auth/login", map[string]string{"username": "root", "password": "another very long password"}, nil, "", "")
	if w.Code != 200 {
		t.Fatalf("new password: %d %s", w.Code, w.Body)
	}
	session = w.Result().Cookies()[0]
	_ = json.Unmarshal(w.Body.Bytes(), &login)
	csrf = login.Data.CSRF

	// Logs and audit output never contain the credential values.
	if _, e = db.Exec(`INSERT INTO connection_events(connection_id,time_ms,state,reason) VALUES('0123456789abcdef0123456789abcdef',?,'connected',?)`, now(), secret); e != nil {
		t.Fatal(e)
	}
	if w = call("GET", "/logs", nil, session, "", ""); w.Code != 200 {
		t.Fatalf("logs: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "another very long password") {
		t.Fatal("logs leaked credential")
	}

	// Logout kills the session.
	if w = call("POST", "/auth/logout", nil, session, csrf, ""); w.Code != 200 {
		t.Fatalf("logout: %d %s", w.Code, w.Body)
	}
	if w = call("GET", "/connections", nil, session, "", ""); w.Code != 401 {
		t.Fatalf("session after logout: %d", w.Code)
	}
}

// TestAUTH01WebSocketRevocation proves logout and session expiry close live
// WebSocket streams, not only future API calls.
func TestAUTH01WebSocketRevocation(t *testing.T) {
	prev := streamSessionCheck
	streamSessionCheck = 50 * time.Millisecond
	defer func() { streamSessionCheck = prev }()
	db, e := sql.Open("sqlite", "file:auth01ws?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(strings.TrimPrefix(migrations.Initial, "\ufeff")); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	httpServer := httptest.NewServer(s.routes())
	defer httpServer.Close()

	login := func(token string, expires int64) {
		if _, e := db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash(token), hash("csrf"), now(), expires); e != nil {
			t.Fatal(e)
		}
	}
	dial := func(token string) *websocket.Conn {
		wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/api/v1/value-stream"
		headers := http.Header{"Origin": []string{httpServer.URL}, "Cookie": []string{"session=" + token}}
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	expectClosed := func(conn *websocket.Conn, label string) {
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					t.Fatalf("%s: stream stayed open", label)
				}
				return
			}
		}
	}

	// Logout closes the live stream.
	login("ws-token-1", now()+60000)
	conn := dial("ws-token-1")
	if _, e = db.Exec("DELETE FROM sessions WHERE token_hash=?", hash("ws-token-1")); e != nil {
		t.Fatal(e)
	}
	s.closeStreams(hash("ws-token-1"))
	expectClosed(conn, "logout")
	conn.Close()

	// Expiry closes the live stream on the next session check.
	login("ws-token-2", now()+60000)
	conn = dial("ws-token-2")
	if _, e = db.Exec("UPDATE sessions SET expires_ms=? WHERE token_hash=?", now()-1000, hash("ws-token-2")); e != nil {
		t.Fatal(e)
	}
	expectClosed(conn, "expiry")
	conn.Close()
}
