package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"mini-scada/migrations"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

const viewTestScene = "{\"schemaVersion\":1,\"canvas\":{\"width\":100,\"height\":100},\"mode\":\"editable\",\"layers\":[{\"id\":\"l1\"}],\"assets\":[],\"objects\":[]}"

type viewHarness struct {
	t      *testing.T
	s      *server
	router http.Handler
	base   string
}

func newViewHarness(t *testing.T) viewHarness {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	migration, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(migration), "\uFEFF") + ";" + migrations.ScreenPublications); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+3600000); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)
	return viewHarness{t: t, s: s, router: router, base: httpServer.URL}
}

func (h viewHarness) do(method, path string, body any, admin bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, h.base+path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", h.base)
	if admin {
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		req.Header.Set("X-CSRF-Token", "csrf")
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	return w
}

func (h viewHarness) data(res *httptest.ResponseRecorder, target any) {
	h.t.Helper()
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if e := json.Unmarshal(res.Body.Bytes(), &envelope); e != nil {
		h.t.Fatalf("decode %s: %v", res.Body, e)
	}
	if e := json.Unmarshal(envelope.Data, target); e != nil {
		h.t.Fatalf("decode data %s: %v", envelope.Data, e)
	}
}

// publishTestScreen creates and publishes one screen, returning id and slug.
func (h viewHarness) publishTestScreen(name, slug string) (string, int) {
	h.t.Helper()
	created := h.do("POST", "/api/v1/screens", map[string]any{"name": name, "slug": slug, "mode": "editable"}, true)
	if created.Code != 200 {
		h.t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	var screen struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	h.data(created, &screen)
	if res := h.do("PUT", "/api/v1/screens/"+screen.ID+"/draft", map[string]any{"expectedVersion": screen.Version, "scene": json.RawMessage(viewTestScene)}, true); res.Code != 200 {
		h.t.Fatalf("draft: %d %s", res.Code, res.Body)
	}
	if res := h.do("POST", "/api/v1/screens/"+screen.ID+"/publish", map[string]any{"expectedVersion": screen.Version + 1}, true); res.Code != 200 {
		h.t.Fatalf("publish: %d %s", res.Code, res.Body)
	}
	return screen.ID, screen.Version + 2
}

func TestViewTokenLifecycleAndScopedRuntime(t *testing.T) {
	h := newViewHarness(t)
	// A token cannot be issued for an unpublished screen.
	created := h.do("POST", "/api/v1/screens", map[string]any{"name": "未发布", "slug": "draft-only", "mode": "editable"}, true)
	var draftScreen struct {
		ID string `json:"id"`
	}
	h.data(created, &draftScreen)
	if res := h.do("POST", "/api/v1/screens/"+draftScreen.ID+"/tokens", map[string]any{}, true); res.Code != 409 {
		t.Fatalf("unpublished token: %d %s", res.Code, res.Body)
	}

	screenID, _ := h.publishTestScreen("发布画面", "published-screen")
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{"expiresInHours": 2}, true)
	if issued.Code != 200 {
		t.Fatalf("issue token: %d %s", issued.Code, issued.Body)
	}
	var token struct {
		ID      string `json:"id"`
		Token   string `json:"token"`
		Expires int64  `json:"expiresMs"`
	}
	h.data(issued, &token)
	if len(token.ID) != 32 || len(token.Token) != 64 || token.Expires <= now() {
		t.Fatalf("token shape: %+v", token)
	}
	// Only the digest is stored; list never returns the plaintext.
	var stored string
	if e := h.s.db.QueryRow(`SELECT token_hash FROM view_tokens WHERE id=?`, token.ID).Scan(&stored); e != nil || stored != hash(token.Token) {
		t.Fatalf("stored hash: %q %v", stored, e)
	}
	listed := h.do("GET", "/api/v1/screens/"+screenID+"/tokens", nil, true)
	if listed.Code != 200 || strings.Contains(listed.Body.String(), token.Token) || strings.Contains(listed.Body.String(), stored) {
		t.Fatalf("list leaked token: %d %s", listed.Code, listed.Body)
	}

	// A bad token and a wrong screen are rejected.
	if res := h.do("POST", "/api/v1/runtime/published-screen/exchange", map[string]any{"token": strings.Repeat("a", 64)}, false); res.Code != 401 {
		t.Fatalf("bad token exchange: %d %s", res.Code, res.Body)
	}
	if res := h.do("POST", "/api/v1/runtime/other-screen/exchange", map[string]any{"token": token.Token}, false); res.Code != 401 {
		t.Fatalf("wrong screen exchange: %d %s", res.Code, res.Body)
	}

	// A valid exchange yields a scoped HttpOnly cookie and the published version.
	exchange := h.do("POST", "/api/v1/runtime/published-screen/exchange", map[string]any{"token": token.Token}, false)
	if exchange.Code != 200 {
		t.Fatalf("exchange: %d %s", exchange.Code, exchange.Body)
	}
	var exchanged struct {
		Slug    string `json:"slug"`
		Version string `json:"version"`
	}
	h.data(exchange, &exchanged)
	if exchanged.Slug != "published-screen" || len(exchanged.Version) != 32 {
		t.Fatalf("exchange payload: %+v", exchanged)
	}
	cookies := exchange.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "view" || !cookies[0].HttpOnly || cookies[0].Path != "/api/v1/runtime/published-screen" {
		t.Fatalf("cookie: %+v", cookies)
	}
	viewCookie := cookies[0]

	// The view cookie alone reaches runtime endpoints but never admin APIs.
	if res := h.do("GET", "/api/v1/runtime/published-screen/scene", nil, false, viewCookie); res.Code != 200 {
		t.Fatalf("runtime scene: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/runtime/published-screen/values?version="+exchanged.Version, nil, false, viewCookie); res.Code != 200 {
		t.Fatalf("runtime values: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/overview", nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("view cookie reached admin API: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/runtime/other-screen/scene", nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("view cookie crossed screens: %d %s", res.Code, res.Body)
	}

	// CSP is present on the view page and on runtime responses.
	page := h.do("GET", "/view/published-screen", nil, false)
	if page.Code != 200 || !strings.Contains(page.Header().Get("Content-Security-Policy"), "frame-ancestors") {
		t.Fatalf("view page CSP: %d %q", page.Code, page.Header().Get("Content-Security-Policy"))
	}
	if scene := h.do("GET", "/api/v1/runtime/published-screen/scene", nil, true); !strings.Contains(scene.Header().Get("Content-Security-Policy"), "'self'") {
		t.Fatalf("runtime CSP: %q", scene.Header().Get("Content-Security-Policy"))
	}

	// Revocation kills both the token and its exchanged session.
	if res := h.do("DELETE", "/api/v1/screens/"+screenID+"/tokens/"+token.ID, nil, true); res.Code != 200 {
		t.Fatalf("revoke: %d %s", res.Code, res.Body)
	}
	if res := h.do("POST", "/api/v1/runtime/published-screen/exchange", map[string]any{"token": token.Token}, false); res.Code != 401 {
		t.Fatalf("revoked exchange: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/runtime/published-screen/scene", nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("revoked session reached runtime: %d %s", res.Code, res.Body)
	}
}

func TestViewTokenExpiryAndCrossOrigin(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("过期画面", "expired-screen")
	// Insert an already-expired token directly: the API refuses to create one.
	if _, e := h.s.db.Exec(`INSERT INTO view_tokens(id,screen_id,token_hash,expires_ms,created_ms) VALUES(?,?,?,?,?)`, strings.Repeat("e", 32), screenID, hash(strings.Repeat("d", 64)), now()-1000, now()-2000); e != nil {
		t.Fatal(e)
	}
	if res := h.do("POST", "/api/v1/runtime/expired-screen/exchange", map[string]any{"token": strings.Repeat("d", 64)}, false); res.Code != 401 {
		t.Fatalf("expired token: %d %s", res.Code, res.Body)
	}
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	var token struct {
		Token string `json:"token"`
	}
	h.data(issued, &token)
	// Cross-origin exchange is refused before touching the token.
	req := httptest.NewRequest("POST", h.base+"/api/v1/runtime/expired-screen/exchange", strings.NewReader(`{"token":"`+token.Token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://attacker.invalid")
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("cross-origin exchange: %d %s", w.Code, w.Body)
	}
}

func TestRepublishAndUnpublishRevokeViewTokens(t *testing.T) {
	h := newViewHarness(t)
	screenID, version := h.publishTestScreen("重发布令牌", "republish-token")
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	var token struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	h.data(issued, &token)
	var expires sql.NullInt64
	if err := h.s.db.QueryRow("SELECT expires_ms FROM view_tokens WHERE id=?", token.ID).Scan(&expires); err != nil || expires.Valid {
		t.Fatalf("expected unlimited link, got expiry %v, error %v", expires, err)
	}
	if res := h.do("POST", "/api/v1/runtime/republish-token/exchange", map[string]any{"token": token.Token}, false); res.Code != 200 {
		t.Fatalf("unlimited link exchange: %d", res.Code)
	}
	// Save a new draft and publish it: old token must be revoked.
	if res := h.do("PUT", "/api/v1/screens/"+screenID+"/draft", map[string]any{"expectedVersion": version, "scene": json.RawMessage(viewTestScene)}, true); res.Code != 200 {
		t.Fatalf("draft: %d %s", res.Code, res.Body)
	}
	if res := h.do("POST", "/api/v1/screens/"+screenID+"/publish", map[string]any{"expectedVersion": version + 1}, true); res.Code != 200 {
		t.Fatalf("republish: %d %s", res.Code, res.Body)
	}
	var revoked sql.NullInt64
	if err := h.s.db.QueryRow("SELECT revoked_ms FROM view_tokens WHERE id=?", token.ID).Scan(&revoked); err != nil || !revoked.Valid {
		t.Fatalf("token not revoked on republish: %v", err)
	}
	if res := h.do("POST", "/api/v1/runtime/republish-token/exchange", map[string]any{"token": token.Token}, false); res.Code != 401 {
		t.Fatalf("revoked token exchanged: %d %s", res.Code, res.Body)
	}
	// A fresh token survives until unpublish, which also revokes it.
	issued = h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	h.data(issued, &token)
	if res := h.do("POST", "/api/v1/screens/"+screenID+"/unpublish", map[string]any{"expectedVersion": version + 2}, true); res.Code != 200 {
		t.Fatalf("unpublish: %d %s", res.Code, res.Body)
	}
	revoked = sql.NullInt64{}
	if err := h.s.db.QueryRow("SELECT revoked_ms FROM view_tokens WHERE id=?", token.ID).Scan(&revoked); err != nil || !revoked.Valid {
		t.Fatalf("token not revoked on unpublish: %v", err)
	}
}

func TestPublishTokenRevocationIsTransactional(t *testing.T) {
	h := newViewHarness(t)
	screenID, version := h.publishTestScreen("事务发布", "transactional-publish")
	if res := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true); res.Code != 200 {
		t.Fatalf("issue token: %d %s", res.Code, res.Body)
	}
	if res := h.do("PUT", "/api/v1/screens/"+screenID+"/draft", map[string]any{"expectedVersion": version, "scene": json.RawMessage(viewTestScene)}, true); res.Code != 200 {
		t.Fatalf("draft: %d %s", res.Code, res.Body)
	}
	if _, e := h.s.db.Exec("CREATE TRIGGER fail_token_revoke BEFORE UPDATE ON view_tokens BEGIN SELECT RAISE(ABORT,'token revoke failed'); END"); e != nil {
		t.Fatal(e)
	}
	if res := h.do("POST", "/api/v1/screens/"+screenID+"/publish", map[string]any{"expectedVersion": version + 1}, true); res.Code == 200 {
		t.Fatalf("publish with failing token revocation succeeded: %s", res.Body)
	}
	var published, draft sql.NullString
	var screenVersion int
	if e := h.s.db.QueryRow("SELECT published_version_id,draft_version_id,version FROM screens WHERE id=?", screenID).Scan(&published, &draft, &screenVersion); e != nil {
		t.Fatal(e)
	}
	if !published.Valid || published.String == draft.String {
		t.Fatalf("screen update escaped rollback: published=%v draft=%v", published, draft)
	}
	if screenVersion != version+1 {
		t.Fatalf("screen version changed despite rollback: %d", screenVersion)
	}
}

func TestViewTokenVersionPinRejectsPostPublishInsert(t *testing.T) {
	h := newViewHarness(t)
	screenID, version := h.publishTestScreen("版本绑定", "version-pinned")
	var oldVersion string
	if err := h.s.db.QueryRow("SELECT published_version_id FROM screens WHERE id=?", screenID).Scan(&oldVersion); err != nil {
		t.Fatal(err)
	}
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	if issued.Code != 200 {
		t.Fatalf("issue: %d %s", issued.Code, issued.Body)
	}
	var created struct {
		ID      string `json:"id"`
		Token   string `json:"token"`
		Version string `json:"version"`
	}
	h.data(issued, &created)
	var bound string
	if err := h.s.db.QueryRow("SELECT version_id FROM view_tokens WHERE id=?", created.ID).Scan(&bound); err != nil || bound != oldVersion || created.Version != oldVersion {
		t.Fatalf("token not bound to published version: %q %q %v", bound, created.Version, err)
	}
	// Publish a new version, then simulate the old race window: a token for the
	// previous version inserted after the publish transaction's revocation.
	if res := h.do("PUT", "/api/v1/screens/"+screenID+"/draft", map[string]any{"expectedVersion": version, "scene": json.RawMessage(viewTestScene)}, true); res.Code != 200 {
		t.Fatalf("draft: %d %s", res.Code, res.Body)
	}
	if res := h.do("POST", "/api/v1/screens/"+screenID+"/publish", map[string]any{"expectedVersion": version + 1}, true); res.Code != 200 {
		t.Fatalf("publish: %d %s", res.Code, res.Body)
	}
	staleID := strings.Repeat("f", 32)
	stalePlain := strings.Repeat("e", 64)
	if _, err := h.s.db.Exec(`INSERT INTO view_tokens(id,screen_id,version_id,token_hash,expires_ms,revoked_ms,created_ms) VALUES(?,?,?,?,NULL,NULL,?)`, staleID, screenID, oldVersion, hash(stalePlain), now()); err != nil {
		t.Fatal(err)
	}
	if res := h.do("POST", "/api/v1/runtime/version-pinned/exchange", map[string]any{"token": stalePlain}, false); res.Code != 401 {
		t.Fatalf("stale-version token exchanged: %d %s", res.Code, res.Body)
	}
	// The same stale token cannot authorize an existing scoped session either.
	secret := strings.Repeat("a", 64)
	if _, err := h.s.db.Exec(`INSERT INTO view_sessions(token_hash,view_token_id,expires_ms) VALUES(?,?,?)`, hash(secret), staleID, now()+60000); err != nil {
		t.Fatal(err)
	}
	if res := h.do("GET", "/api/v1/runtime/version-pinned/scene", nil, false, &http.Cookie{Name: "view", Value: secret}); res.Code != 401 {
		t.Fatalf("stale-version session reached runtime: %d %s", res.Code, res.Body)
	}
}

func TestViewSessionRenewal(t *testing.T) {
	h := newViewHarness(t)
	id, _ := h.publishTestScreen("持续展示", "always-on")
	base := "/api/v1/runtime/always-on"
	for _, hours := range []int{0, 2} {
		body := map[string]any{}
		if hours > 0 {
			body["expiresInHours"] = hours
		}
		var token struct {
			Token     string
			ExpiresMs int64
			ID        string
		}
		h.data(h.do("POST", "/api/v1/screens/"+id+"/tokens", body, true), &token)
		cookie := h.do("POST", base+"/exchange", map[string]any{"token": token.Token}, false).Result().Cookies()[0]
		setDeadline := func(ms int64) {
			if _, err := h.s.db.Exec("UPDATE view_sessions SET expires_ms=? WHERE token_hash=?", ms, hash(cookie.Value)); err != nil {
				t.Fatal(err)
			}
		}
		setDeadline(now() + 60000)
		if r := h.do("POST", "/api/v1/runtime/another/renew", nil, false, cookie); r.Code != 401 {
			t.Fatal("wrong screen", r.Code)
		}
		r := h.do("POST", base+"/renew", nil, false, cookie)
		if r.Code != 200 {
			t.Fatal(r.Code, r.Body.String())
		}
		refreshed := r.Result().Cookies()
		if len(refreshed) != 1 || refreshed[0].Value != cookie.Value || !refreshed[0].HttpOnly || refreshed[0].Path != base || refreshed[0].MaxAge < 3600 {
			t.Fatal("missing scoped renewal")
		}
		var until int64
		if err := h.s.db.QueryRow("SELECT expires_ms FROM view_sessions WHERE token_hash=?", hash(cookie.Value)).Scan(&until); err != nil {
			t.Fatal(err)
		}
		if hours > 0 && until != token.ExpiresMs || hours == 0 && until < now()+viewSessionTTL-5000 {
			t.Fatal("incorrect expiry", until)
		}
		if hours == 0 {
			setDeadline(now() - 1)
		} else {
			if res := h.do("DELETE", "/api/v1/screens/"+id+"/tokens/"+token.ID, nil, true); res.Code != 200 {
				t.Fatal("revoke", res.Code)
			}
		}
		if r := h.do("POST", base+"/renew", nil, false, cookie); r.Code != 401 {
			t.Fatal("expired or revoked session renewed", r.Code)
		}
	}
}
